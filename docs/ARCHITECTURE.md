# Hearth — Architecture

## Processes

```
Browser (PWA) ──127.0.0.1 + session token──┐
                                           ▼
              hearthd  (user service, systemd --user, runs as the logged-in user)
              ├─ api/        HTTP + WebSocket, auth, CSRF/Origin/Host checks
              ├─ collect/    metrics samplers (cpu, mem, disk, gpu, sensors, net, battery)
              ├─ discovery/  apps, tools, packages, games, docker, services, ports
              ├─ actions/    typed actions with risk levels
              ├─ alerts/  scheduler/  reports/  terminal/
              └─ store/      SQLite (WAL) + in-memory ring buffers
- - - - - - - - - - - privilege boundary - - - - - - - - - - -
   kernel (/proc, /sys, hwmon, NVML)   D-Bus system services          hearth-broker (root)
   read-only, no root                  systemd, PackageKit, NM,       socket-activated, exits
                                       UPower, UDisks2, logind,       after 60 s idle; closed
                                       timedated, hostnamed           allowlist: Docker API
                                       → polkit prompts               subset, smartctl, root
                                                                      timers, ss -p for all users
```

- **hearthd**: `/usr/bin/hearthd`, unit `/usr/lib/systemd/user/hearthd.service`. Never root (refuses to start if `euid == 0`).
- **hearth-broker**: `/usr/bin/hearth-broker`, `hearth-broker.socket` at `/run/hearth/broker.sock` mode `0660`, group `hearth`. Speaks a small JSON-RPC over the Unix socket. Checks the caller with `SO_PEERCRED` (uid must be in group `hearth`). Every method is in a static allowlist; destructive methods call polkit `CheckAuthorization` for the caller before acting. No "exec arbitrary command" method exists; the one interactive method, `docker.containers.exec`, runs a fixed `/bin/sh` under SECURITY S12a. Methods are calls (one answer), streams (items until the end) or sessions (items both ways, e.g. terminal input and resize).
- **Uninstall (v1.7)**: `uninstall.authorize` keeps one authorized plan per operation in `/var/lib/hearth/uninstall/<op>/` (root, 0700) for 30 minutes; `unit.disable`, `pkg.purge` and `leftovers.archive` are checked against it and run once each. Work happens in oneshot units, so the broker gains no capability: `hearth-purge@.service` (`dpkg --purge`), `hearth-archive@.service` and `hearth-restore-leftovers@.service` (`hearth-broker archive|unarchive <op>`, archives in `/var/lib/hearth/removed/<op>/`), and `hearth-removed-clean.timer` (daily, 7 days).
- **Stacks (v1.5)**: state in `/var/lib/hearth/stacks/<name>/` (spec, canonical compose JSON, `secrets.env`), written only by the broker. Work happens in oneshot units, so the broker gains no capability and no view of home: `hearth-stack@.service` (Compose), `hearth-pathcheck@.service` (bind checks, one instance per connection to the root-only `hearth-pathcheck.socket`), `hearth-backup@.service` and `hearth-restore@.service`. Import reads the project in `hearthd`, as the user; the broker treats what it sends as untrusted (SECURITY S12b).

- **Hissa and Tabib helpers** (spec `docs/specs/hissa-tabib.md`, SECURITY S26): `hearth-netd` (`/usr/bin/hearth-netd`, `hearth-netd.service`, resident, root with only `CAP_NET_ADMIN CAP_BPF`, `/run/hearth/netd.sock`) and `hearth-fixd` (`hearth-fixd.socket` at `/run/hearth/fixd.sock`, exits after 60 s idle). Both sockets are `root:hearth 0660` and speak JSON lines with a v1 envelope (`internal/helper/proto`, schemas generated from the Go types into `internal/helper/proto/schema/`), served by `internal/helper/server` (SO_PEERCRED, closed dispatch table, deadlines) and audited by `internal/helper/audit` to `/var/log/hearth/audit.log`. hearthd talks to them through `internal/helper/client`, which checks every reply against the schemas, and shows them on Settings (Helpers card, `GET /api/v1/helpers/status`, `GET /api/v1/helpers/audit`). `hearth-helperctl` is the developer's command-line client.
- **Hissa meter** (spec Phase 2): `internal/helper/netd` in `hearth-netd` follows NetworkManager over the system bus and, only while the network is metered, installs table `inet hissa` through `google/nftables` (counting rules, and `accept`, `drop` or a rate limit per app from the network's profile and its caps, spec Phases 4 and 5), follows cgroups with inotify, reads counters every 5 s and streams `NetworkChanged`, `CountersFlush` (each minute), `UnitSeen`, `CapEvent` and `AppBlocked` to a `Subscribe` connection; `/var/lib/hearth/netd/{networks,state,control}.json` hold network memory, the open session and the profiles; `usage.json` and `usage-days.json` hold what each app used per day, which day and cycle caps count. On the Hearth side, `internal/hissa` subscribes (with backoff), stores each flush as differences in `hissa_usage` and `hissa_session_apps` (migration 0026), names Docker containers through the broker, publishes WebSocket topic `hissa`, and serves `GET /api/v1/hissa/{status,apps,networks,networks/{id}}` and `PUT /api/v1/hissa/networks/{id}` (policy, profile and data plan), plus the profiles, `POST once` (an app's action for this session) and `GET events` (migration 0029). A cap or a blocked app is notified once through the alert channels (`internal/alerts`). The UI is `#/hissa` and a Metered entry in the status strip. **Deferral** (spec Phase 8): a profile may hold background downloads (`defer_updates`). netd's `Holder` stops apt's timers over systemd's D-Bus and sets snapd's `refresh.metered`, in its own goroutine, with `/var/lib/hearth/netd/hold.json` written first; PackageKit, Flatpak's system helper, Docker and apt's services get implied block rules, unless the profile has its own. `DeferChanged` says what is held. `internal/hissa/deferral.go` keeps the waiting list (`hissa_deferred`, migration 0032), pauses Sayl on the session bus, and queues Docker downloads through the action registry's `Intercept`; when nothing is held and a network is connected, one worker releases the list in order. Its routes are `GET` and `PUT /api/v1/hissa/deferred`, `POST deferred/{id}/run` and `DELETE deferred/{id}`. The production web build packs the translation strings (`web/src/lib/i18n/pack.ts`).
- **Tabib diagnosis** (spec Phase 3): `internal/helper/fixd` in `hearth-fixd` reads the machine fingerprint and runs eight automatic probes, one per `RunProbe` call. A probe sees only an `Env`: files under a root path (`internal/helper/sysroot`, on `os.Root`) and four service answers (kernel log through `journalctl`, UPower, fwupd, fprintd), so CI runs every probe on the trees in `internal/helper/fixd/testdata/sysroots`. `cmd/hearth-tabib capture` writes such a tree from a closed file list. `internal/tabib` in hearthd starts a run when the page asks, stores fingerprint, runs and evidence (migration 0027) and publishes topic `tabib`; nothing runs on a timer. **Guided probes** (spec Phase 6) need the user and run one at a time, with the least privilege that works: `hearth-fixd` puts the machine to sleep with a wake alarm, watches keys and touchpad, and takes one camera picture (`fixd.Devices`, a fake in tests); hearthd itself, as the user, changes the brightness through logind, records with `pw-record` and asks `fprintd`. The last tries are in `tabib_guided` (migration 0030); the picture stays in memory until the user has answered. `test/vm` boots a real system (QEMU) and runs `hearth-fixd` in its packaged sandbox. **Fixes** (spec Phase 7): `internal/helper/fixd/fix` turns a recipe (JSON, `recipes/` in the binary or `/etc/hearth/tabib/recipes`) into files, settings and packages through a closed list of step types. `DryRunRecipe` returns every change and the hash of the plan; `ApplyRecipe` wants that hash back, writes a restore point (`/var/lib/hearth/tabib/restore/<id>.json`, with backups by sha256 beside it) before the first change, and undoes what it did if a step fails; a change that was cut off is undone when the helper next starts. Work outside the helper's sandbox (initramfs, hwdb, udev, sysfs, apt) is done by fixed oneshot units `hearth-fix-*.service`. The restore points are the truth; hearthd mirrors them in `tabib_fixes` (migration 0031) so the page has the history while the helper is away, and runs one fix at a time in the background. `hearth-tabib status|revert|revert-all` uses the same engine and lock from a terminal, without Hearth or a message bus.
- **Tabib boot-level fixes** (spec Phase 9): `internal/helper/fixd/fix/boot.go` puts a kernel parameter in a trial menu entry that GRUB or systemd-boot starts once, and `promote` writes the lasting drop-in only after `VerifyFix` passed in that start; a trial that did not come up is undone by the next call. `internal/polkit` asks for the password (also used by the broker). `internal/tabib/kernel.go` compares the automatic probes on a new kernel with the last run on the one before.
- **Fusha, disk space** (spec `docs/specs/fusha.md`, SECURITY S16m to S16t): `internal/fusha` in hearthd. A scan runs as `hearthd fusha-scan <request>` in a transient unit of the user's manager (`internal/fusha/scan`: one file system, allocated blocks, hard links once, folder kinds) and leaves a snapshot file in `$XDG_DATA_HOME/hearth/fusha/`; hearthd follows it on WebSocket topic `fusha`, stores the figures (migration 0034) and reads the snapshot only while the map is open. The whole disk goes through the broker (`internal/broker/diskspace.go`, `internal/fusha/system`, `internal/fusha/ghost`). The catalog of tool caches is `internal/fusha/catalog/data/*.toml`; `internal/fusha/caches.go` finds what it names, with models one by one, and says how each is cleaned. Whatever is removed goes through one engine, `internal/fusha/clean`, run as `hearthd fusha-work <request>` in a unit of the user's manager: it looks at each target again on open folders, moves it to the XDG trash, and answers line by line, so a run that is cut short can still be recorded. Plans and held items are rows (`fusha_plans`, `fusha_ops`). The same worker describes the projects of a scan (Git, lock files, `.hearth-keep`, programs working in them), and a rebuild is a command from the table in `internal/fusha/rebuild.go`, run in a unit of its own. Routes: `/api/v1/fusha/{summary,scans,tree,findings,projects,keep,plans,ops,ghost,growth,settings}`. The UI is `#/fusha`. The system's own leftovers (`junk.go`) are measured after each scan and again at every preview: apt, journal and crash dumps go through three broker methods, unused Flatpak runtimes and old Snap revisions through `internal/pkgs`, old Trash items through the worker; packages are links to Uninstall completely. Docker's part (`docker.go`) asks `internal/docker` (`space.go`) what images, stopped containers, build cache, volumes and logs take and has it remove them, last in a plan. `#/space`, the page before this one, leads here; its kernel rule is `internal/kernels` and its rule action `files/trash` is `internal/filetrash`.

## Directory layout

```
hearth/
  CLAUDE.md
  Makefile
  go.mod
  cmd/
    hearth/       # read-only CLI: GET to 127.0.0.1 with a read-only token (SECURITY S2a)
    hearthd/main.go
    hearth-broker/main.go
  internal/
    api/          # router, middleware (auth, origin, host, csp, ratelimit), ws hub
    auth/         # launch token file, bearer session keys
    store/        # sqlite open/migrate, ringbuf, downsampler, audit log
    model/        # Item, Action, Risk, Metric types shared by modules
    collect/      # cpu.go mem.go disk.go gpu_nvml.go gpu_sysfs.go sensors.go net.go battery.go proc.go
    discovery/    # desktop.go appimage.go path.go dpkg.go flatpak.go snap.go pip.go npm.go docker.go games_steam.go games_lutris.go games_heroic.go systemd.go ports.go
    actions/      # registry, risk, preview/simulate, undo
    docker/       # client wrapper via broker
    pkgs/         # PackageKit + per-manager adapters
    services/     # systemd D-Bus wrapper
    launch/       # app launch: Exec= parsing, transient app-hearth-<id>@<n>.service via the user manager (D-Bus)
    netinfo/      # sock_diag, interfaces, NM
    settings/     # Settings page: hostnamed, timedated, logind, NetworkManager, PipeWire (wpctl), autostart
    alerts/       # rules, evaluator, hysteresis, channels
    scheduler/    # systemd timer generator, history from journal
    terminal/     # pty sessions
    reports/      # html/md renderers
    broker/       # client (hearthd side) + server (broker side) + allowlist
    stacks/       # v1.5: Apps, import dry-run; spec validation shared with the broker
      spec/       # the stack spec: strict JSON decoding and the S12b rules, no I/O (imported by the broker)
    modes/        # v1.6: mode files, triggers, snapshots, approvals (extends profiles/)
    session/      # v1.6: session settings a mode sets: GNOME wallpaper and Do Not Disturb (gsettings), desktop detection, backlight choice
    automations/  # v1.8: Automations: storage, API, from 12.3 the engine (SECURITY S15d)
      spec/       # the spec and the one validator, no I/O (editor, templates, import, migrations)
    uninstall/    # v1.7: Uninstall completely: resolver, leftover path rules and matching, plan, run and undo (SECURITY S16k, S16l)
      rules/      # the leftover path rules, operation IDs, manifests and tar shapes, no I/O (shared with the broker)
      archive/    # the root side: jobs, the archive and restore steps its units run, dpkg's status as root reads it
    dbusx/        # small helpers over godbus
    safeexec/     # the ONLY place allowed to call os/exec; validates args
    secret/       # S19: which env names and values are masked, for hearthd and the broker
    imageref/     # Docker image reference grammar, for the broker and the stack spec
  web/
    index.html
    src/
      app.ts  routes/  lib/api.ts  lib/ws.ts  lib/i18n/en.json
      components/  styles/tokens.css
    vite.config.ts
  packaging/
    nfpm.yaml
    systemd/hearthd.service  hearth-broker.socket  hearth-broker.service
    polkit/org.hearth.policy
    apparmor/usr.bin.hearthd  usr.bin.hearth-broker
    desktop/hearth.desktop
    scripts/postinstall.sh  preremove.sh  postremove.sh
  test/
    itest/        # Debian 13 container with systemd + docker, Go integration tests
    e2e/          # Playwright
  docs/
```

## Conventions

- **Go**: Go 1.22+ `net/http` routing (`mux.HandleFunc("GET /api/v1/containers", ...)`). Context everywhere, timeouts on every external call (D-Bus 5 s, exec 10 s default). Errors wrapped with `%w`. `log/slog` JSON logs, never log secrets.
- **os/exec only inside `internal/safeexec`**. `safeexec.Run(ctx, bin, args...)` resolves `bin` against an allowlist of absolute paths, validates each arg with a per-command validator, never uses a shell. A lint rule forbids importing `os/exec` elsewhere.
- **API**: REST under `/api/v1`, JSON. Live data over one WebSocket `/api/v1/ws` with topic subscriptions (`metrics`, `procs`, `launcher`, `launcher.cards`, `docker` (snapshots + events), `alerts`, `logs:<id>`, `term:<id>`). Server sends only deltas.
- **Actions endpoint**: `POST /api/v1/actions/{kind}/{action}` body `{ "target": "...", "params": {...}, "preview": true|false, "confirm": "<name>" }`. `preview: true` returns what would happen without doing it. Destructive actions without a prior preview token are rejected.
- **Database**: migrations in `internal/store/migrations/NNNN_*.sql`, applied at start. Tables: `items_override`, `homepage_tiles` (the Launcher's services), `launcher_hosts`, `launcher_background`, `launcher_seen`, `alert_rules`, `alert_events`, `metrics_1m`, `metrics_1h`, `audit_log`, `jobs`, `profiles`, `settings`. In v1.6 `profiles` migrates to modes: definitions move to TOML files in `~/.config/hearth/modes/`, and the database keeps arming, active mode, snapshots and approvals (`mode_arming`, `mode_active` with its snapshot, `mode_approvals`).
- **Sampling**: 1 s while a UI client subscribes to live metrics; 15 s otherwise (alerts only). Process sampling only while the processes page is open (or for alert rules that need it).
- **Discovery**: full scan at start, then incremental via fsnotify / D-Bus signals / Docker `/events`. Debounce bursts (500 ms).
- **Frontend**: Svelte 5 runes, TypeScript strict. No `{@html}`. All data rendered as text. One bundle for the pages of v1.10; each page added since is a chunk of its own with its strings (`lib/lazy.ts`, at most 40 KB gzipped), and xterm.js and uPlot load when needed. CSS tokens in `styles/tokens.css` (the Ember design, `docs/design/ember.md`): dark by default, light, or the system's, chosen per browser; `theme.ts` resolves the choice into `data-theme` on `<html>`.
- **i18n**: `en.json` and `ar.json` with the same keys and placeholders (tested); only the chosen one is loaded, before the app mounts, and `applyLang` sets `lang` and `dir` on `<html>`. The choice lives in localStorage, per browser, and a change reloads the page, because pages read messages as they are built. Numbers use tabular figures, and Arabic keeps Western digits and the Gregorian calendar (`locale()`). Right to left: CSS uses logical properties (`check-forbidden.sh`; the one physical rule is marked `rtl-physical`). `t()` isolates every value, format functions and `ltr()` keep sizes and `a → b` whole (they survive `t()` and attributes, which `<bdi>` does not), inline elements and text cells take `unicode-bidi: plaintext`, and an Arabic message opening with a Latin word starts with U+200F so that auto-direction reads it as Arabic. Charts, code, logs and the terminal stay left to right. What the daemon words stays English: reasons in `detail`, errors, exported reports and the default rule names.
- **Config history** (S29): `hearth-config-snapshot.service` (hourly, around apt and around the broker's own writes) compares `/etc` with the last snapshot and stores what changed, as compressed contents by SHA-256 and one list per snapshot (`internal/confhist`). The broker reads the store and answers masked views; `config.undo` and `config.merge` write a plan, run `hearth-config-check.service` on it and then `hearth-config-undo.service`. hearthd (`internal/etchist`) adds causes from its own audit log, the units to reload and the package's default.
- **Updates explained** (S30): `internal/updwhy` turns apt's simulation, version tables, marks and sources into reasons. It runs in two workers of hearthd (`updates-look`, `updates-check`) that leave `look.json` and `check.json` in the data folder. `internal/updates` keeps the last look, adds what only hearthd knows (since when a package is held, running services, restarts, the metered network) and serves `/api/v1/updates`. The broker reads the log of unattended-upgrades and starts `hearth-updates-repair.service`. `internal/debver` compares versions as dpkg does.
- **Restore points** (S31): `internal/points` is the root side: the store, saving package files, the look at the system, the plan and the rollback. Each step is a oneshot of the broker's binary (`hearth-point`, `-plan`, `-rollback`, `-health`), so it goes on when hearthd or the broker stops. apt starts `/usr/lib/hearth/apt-hook` before it changes packages and the look afterwards (`/etc/apt/apt.conf.d/20hearth`). `internal/restore` is hearthd's side: it works out what an update will change, asks for the point, and tells once when something stopped working. Requests and answers between broker and units are files in the store.
- **Full restore points** (S32): `internal/fullpoint` finds the disks, checks what is possible, makes, compares and restores, with two providers (`copy`, `snapper`). `hearth-full-plan` only reads, `hearth-full` writes points, `hearth-full-restore` writes the system. Each opens the disk it needs in its own mount namespace (`Desk`), so nothing is mounted for others. A journal file from before the first change makes a cut restore repeatable. `cmd/hearth-rescue` is the same code behind a text menu; as `init=` it starts in place of systemd (`packaging/grub/42_hearth_rescue`, `internal/grubcfg`). A copy of it lies beside the points. `test/vm/tests/full.sh` damages four reference machines (`test/vm/layouts.sh`) and brings them back.
- **Backups of files** (S33): `internal/filebackup` keeps plans and runs (tables `file_backups`, `file_backup_runs`), decides what is due and watches udisks2 for disks. Each job (`look`, `place`, `init`, `run`) is `hearthd backup-work` in a transient unit of the user; request, progress, answer and stop signal are files in `$XDG_DATA_HOME/hearth/backups`, so hearthd finds a job again after its own restart. `internal/restic` builds the environment of each kind of target and reads restic's JSON, `internal/safeexec/restic.go` holds the only argument lists there are, `internal/diskid` finds the physical disks under a folder. What may be left out comes from Fusha's catalog. `test/vm/tests/backups.sh` has a USB disk with NTFS, LUKS and a power cut. `internal/proof` makes runs and tests them, for this and for the system's own backup: `internal/sysbackup` has root's oneshot (`hearth-system-backup.service` and its timer, files in `/var/lib/hearth/sysbackup`), the broker's methods `backup.system.*` and hearthd's page.
- **App permissions** (S34): `internal/flatperm` reads each Flatpak installation (metadata, overrides at every level), the permission store and the documents portal over the session bus, combines them as Flatpak does, and judges by the fixed rules in `rules.go`. `edit.go` changes one right in an override and keeps every other line. Writing is `hearthd flatpak-override` in a transient unit of the user. Tables `flatpak_rights` (what each app asked for at the last look, to notice what an update adds) and `flatpak_changes` (for undo). hearthd looks again only when Flatpak's `.changed` files are newer. `test/itest/flatpak.sh` has the real Flatpak with a runtime made of busybox.
- **Shared folders** (S35): `internal/samba` reads `testparm`, checks folders and runs `net usershare` in a transient unit of the user's; `internal/sambaroot` is root's side (`hearth-broker samba`, started by `hearth-samba.socket` for one request each): `smbstatus`, `pdbedit`, the files of the user shares and `smbpasswd`. `hearth-sambashare@.service` adds one account to one group.
- **Tailscale** (S35): `internal/tailnet` asks tailscaled's socket for its status and for what is published. `internal/loose` reads JSON whose form changes between versions, field by field; both use it.
- **AI clients** (S36): `internal/mcp` answers `/mcp` with the official Go SDK. hearthd gives it a reader for a closed list of `GET` routes (`internal/api` `Reader`), whose context is marked by `internal/readonly`. `hearth mcp` is the bridge from standard input and output.
- **The areas together**: `internal/areas` reads the same closed list of routes as the AI clients and gives `GET /recovery` (Home's headline), `GET /areas/<name>` (the `hearth` commands) and the lines of the weekly report. Nothing is stored and nothing is asked twice: it is computed when a page, a command or the report wants it.

## Design direction
- Calm dashboard, not a crowded admin panel. One accent color (warm amber), status colors only for status.
- Fonts: bundled IBM Plex Sans, IBM Plex Sans Arabic and JetBrains Mono (no CDN); the Arabic face is fetched only when Arabic is drawn.
- A collapsible grouped rail, a pulse strip on every page, and an inspector drawer beside every list; health ring, Needs attention and a draggable card grid on Home.
- Motion ≤ 150 ms, respect `prefers-reduced-motion`. Comfortable / compact density toggle.
- Keyboard first: Ctrl+K palette, `g d` → Docker, etc.
- Empty states explain and offer the next step (e.g. "Docker is not installed").
- Reversible actions: no dialog + Undo toast. Destructive: dialog, type-to-confirm for high impact.
