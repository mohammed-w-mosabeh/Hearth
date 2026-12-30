# Hearth modules: Hissa and Tabib (حصة وطبيب): Claude Code build spec

Hissa and Tabib are two new modules for Hearth, Mohammed's existing local web control panel for his Debian machine, which he plans to release as open source. Hissa is a metered-network mode: on a phone hotspot or while travelling, it counts data per app, allows, throttles or blocks each app by profile, enforces MB caps, and defers updates, Docker pulls and Sayl downloads until an unmetered network. Tabib is a laptop hardware fixer: it diagnoses sleep, brightness, microphone, camera, touchpad, fingerprint and more, applies known fixes for the exact model as removable drop-in files with a restore point before each one, verifies each fix with a probe, and undoes it in one click or from a TTY. Phase 1 delivers the shared foundation both need: two small root helpers in Go that accept only typed commands over Unix sockets, an audit log, and the web UI hardening a root-capable local dashboard requires.

> How to use: this spec is for the existing Hearth repo. Save it as `docs/specs/hissa-tabib.md`, merge the CLAUDE.md block (section 13) into Hearth's CLAUDE.md as a new section, then paste the Phase 1 prompt (section 14) into Claude Code.

## 1. Summary and goals

Both modules follow one rule: the Hearth web UI never runs as root. It talks to small privileged helpers over Unix sockets, and each helper accepts only a fixed list of typed commands. Two helpers, not one, so each keeps the smallest privilege: the network helper (`hearth-netd`) never writes files in `/etc`, and the fix helper (`hearth-fixd`) never stays resident. Hearth's own stack and database were not checked for this spec (the repo was not seen). The modules therefore plug in through the helper protocol, which is language-neutral, and Phase 0 maps the real Hearth code before any glue is written. If an assumption about Hearth is wrong, keep the module boundaries and the helper protocol, and adapt only the glue.

Phase numbers in this spec are local to it. They come after Hearth's own roadmap (phases 1 to 7, design, the homelab launcher replacement, and the modes switcher). The recommended order of the original plan is kept: S0, then H1, T1, H2, H3, T2, T3, H4, T4, H5, T5. Hissa goes first because it saves data every day on a hotspot, and its read-only first step carries no risk.

Product goals

1. On a metered network, only allowed apps reach the internet, each app and each network can have a MB cap, and heavy background work waits for an unmetered network.
2. Per-app usage the user can trust: the sum of per-app MB matches vnStat's interface total within 5%.
3. Laptop hardware problems found with evidence, fixed with model-specific recipes, verified by a probe, and always reversible.
4. No fix can leave the machine unbootable: boot-level changes are tried once before they are kept.

Engineering goals

1. Least privilege: no shell strings, no raw nft or bash snippets, no paths outside a whitelist ever cross a helper socket.
2. Every privileged action is written to an append-only audit log and shown in Hearth.
3. The resource budget (section 5) is a release blocker checked in CI, not a goal.
4. Every change Tabib makes is a drop-in file with a `hearth-tabib` prefix, so `ls /etc/**/hearth-tabib*` lists every change it ever made.
5. Probes and rule compilers are testable without hardware or root: probes read from a root path argument, and the nft rule compiler is tested with golden files.

Success measures

- Phase 1: Hearth calls `Ping` on both helpers; a request from another origin is refused.
- Phase 2 (H1): on the phone hotspot, per-app MB sums match vnStat within 5%, and idle cost meets the budget.
- Phase 7 (T3): apply then revert leaves every touched path byte-identical (hash check).
- Phase 9 (T4): in a VM, a deliberately broken trial parameter fails once and the next boot comes back unchanged.

## 2. Target users

| User | Context | Jobs to be done |
|---|---|---|
| Mohammed (first user) | Debian with GNOME on a laptop, phone hotspot when the line is down, frequent power and internet cuts, Docker homelab, Sayl for downloads | Stop background updates and pulls from eating the hotspot; see which app used the data; fix his laptop's hardware issues safely |
| Linux laptop users on hotspots or travel | GNOME or KDE, Flatpak and Snap apps | TripMode-style allow-list and caps on Linux, with update deferral |
| Linux users with flaky laptop hardware | Sleep, brightness, mic, camera, touchpad or fingerprint broken after install or kernel upgrade | Find out what is broken, apply a known fix for the exact model, undo it if it fails |
| Open-source Hearth users and contributors | Install Hearth from its repo | Trust that a local dashboard with root helpers cannot be abused by a web page; contribute recipes through pull requests |

## 3. Features

### 3.1 MVP (Phases 1-9)

Shared foundation (Phase 1)

- Two root helpers with typed JSON-lines commands over Unix sockets owned `root:hearth`, mode `0660`. (original)
- Append-only audit log of every privileged action, shown in Hearth. (original)
- Web UI hardening: bind 127.0.0.1 only, Host and Origin checks against DNS rebinding, random session token at install, CSRF tokens, rate limits and confirm dialogs for destructive or boot-level actions. (original)
- Debian packaging: `hearth-netd` as a service, `hearth-fixd` socket-activated, `hearth` group created on install. (original)

Hissa: metering and identification (Phase 2)

- Metered detection from NetworkManager's `Metered` property plus Hissa's own per-network memory. (from Android Data Saver, Windows metered connection)
- App identification from systemd per-app cgroup scopes, learned through D-Bus `UnitNew` and `UnitRemoved`, no polling. (original)
- Unknown bucket for traffic with no known scope, resolved once through NFLOG, `sock_diag` and `/proc`. (from picosnitch)
- Per-app counting per network, session, day and billing cycle, with nftables kernel counters. (from TripMode, GlassWire)
- Status strip on Hearth's top bar and an Apps screen with sparklines. (from GlassWire)
- Docker containers shown by name using Hearth's Docker inventory. (original)
- vnStat as a cheap cross-check of Hissa's sums. (from vnStat)

Hissa: control (Phases 4-5)

- Profiles per network (Hotspot strict, Travel, Home) with allow, throttle or block per app. (from TripMode, Little Snitch, OpenSnitch, Portmaster)
- Essentials set always allowed: DHCP, DNS through systemd-resolved, NetworkManager, Hearth, the Hissa daemon. (original)
- Fail-open by default; strict profiles may choose fail-closed. (original)
- Session, day and cycle caps that block an app when reached. (from TripMode, NetLimiter)
- Throttle verdict per app. (from NetLimiter)
- Burn-rate forecast: "At this rate the cap runs out in 40 minutes", from the last 5 minutes of counters. (original)
- Alerts through Hearth's channels (desktop, WhatsApp or phone) when a cap is near or reached, or an unknown app connects. (from GlassWire)
- Unknown-app prompt: allow once, allow always for this profile, keep blocked. (from Little Snitch, OpenSnitch, Portmaster)
- One-click "pause Hissa" in the UI. (original)

Hissa: deferral (Phase 8)

- One deferred queue across apt, unattended-upgrades, Snap, Flatpak, PackageKit, Docker pulls and Sayl, released together on the next unmetered network. (original)
- "Waiting for unmetered" screen with "run now anyway" per item. (original)
- Sets NetworkManager `connection.metered=yes` when Hissa marks a network metered, so every metered-aware tool behaves. (original)
- Sayl "wait for unmetered" per download, like Android's "download over Wi-Fi only", through a small control API added to Sayl. (original)

Tabib: diagnosis (Phases 3 and 6)

- Machine fingerprint from DMI, CPU, GPU, kernel and Debian release. (from hw-probe)
- Automatic probes: brightness interfaces, camera devices, touchpad devices, fingerprint reader support, Wi-Fi and Bluetooth, battery and thermals, firmware updates through fwupd. (from hw-probe, Canonical Checkbox, fwupd)
- Guided probes: sleep and resume, microphone level, camera frame, brightness keys, touchpad gestures, fingerprint enroll test. (from Canonical Checkbox)
- `hearth-tabib capture` saves sysfs and log snapshots as test fixtures. (original)
- Detection of missing firmware and driver packages. (from ubuntu-drivers, Linux Mint Driver Manager)

Tabib: fixes (Phases 7 and 9)

- Declarative recipes with whitelisted step types, each with an automatic undo. (original)
- Drop-in-only changes, never edits of existing system files. (original)
- Restore point before every fix; Btrfs snapshot too when snapper or Timeshift is present. (original)
- Dry-run diff of every file and command before apply. (original)
- Verify probe after every fix: "Did this fix it?", then keep or revert. (from Windows troubleshooters)
- TTY CLI: `hearth-tabib status`, `revert <id>`, `revert-all`, which works without the web UI or desktop. (original)
- Trial boot for boot-level fixes through `grub-reboot` (or `bootctl set-oneshot`), promoted only after a passing verify. (original)
- Kernel regression watch: after a kernel upgrade, re-run automatic probes on first boot, compare with the last good run, offer the previous kernel. (original)
- Local recipes for Mohammed's own laptop model first. (original)

### 3.2 Later

- Hotspot fingerprinting: recognise a phone hotspot the first time it is seen (iPhone subnet 172.20.10.0/28, phone-maker gateway MAC, USB tether interface), then ask once. (original, Phase 10)
- Modes integration: Hearth's travel mode selects the Hissa strict profile, holds updates and pauses heavy homelab containers in one switch. (original, Phase 10)
- History screen: usage per day per network, top apps per cycle. (from GlassWire, Phase 10)
- eBPF `cgroup_skb` backend behind the same `Engine` interface, only if measurements show nftables rule churn costs too much. (original, Phase 10)
- Community recipe repo with CI schema linter, signed index (minisign or the fwupd/LVFS approach), evidence counts per model and kernel range, opt-in anonymised sharing with payload preview, model profile page. (from hw-probe, linux-hardware.org, fwupd and LVFS, Phase 11)
- Polkit actions for the riskiest commands (`ApplyRecipe` with boot risk), so the OS asks for the admin password even if Hearth is compromised. (original)
- Remote access to Hearth with its own auth, off by default. (original)

## 4. Tech stack

The Hearth modules (`modules/hissa`, `modules/tabib`) use whatever stack Hearth already uses; Phase 0 records it. The table covers the new parts.

| Layer | Choice | Version | Why |
|---|---|---|---|
| Helper language | Go | 1.24+ | One static binary each, about 8 to 15 MB RSS, no runtime to install, mature libraries; Rust is an equal choice only if Hearth already uses Rust |
| nftables | github.com/google/nftables | latest | Netlink nftables from Go; no shelling out to `nft` |
| D-Bus | github.com/godbus/dbus/v5 | v5 | systemd `UnitNew` / `UnitRemoved`, NetworkManager `Metered`, UPower, fprintd |
| systemd glue | github.com/coreos/go-systemd/v22 | v22 | Socket activation for `hearth-fixd`; journal reads |
| eBPF (later) | github.com/cilium/ebpf | latest | Only if the eBPF backend is ever needed |
| SQLite in helpers | modernc.org/sqlite | latest | Pure Go if a helper ever needs local state; the MVP keeps helper state in JSON files |
| Recipe parsing | a maintained YAML library + JSON Schema validator | latest | Recipes are data; validate against a schema before use |
| Protocol schemas | JSON Schema files in `helpers/proto/schema/` | draft 2020-12 | Language-neutral contract so Hearth's backend can validate in any language |
| Hearth modules | Hearth's existing backend and UI stack | as in repo | Do not add a second stack |
| Hearth database | Hearth's existing DB (SQLite assumed) | as in repo | Tables in section 7 map to it |
| Charts | inline SVG sparklines | n/a | No heavy chart library |
| Firewall | nftables, own `table inet hissa` | kernel nftables | Readable with `nft list ruleset`, no compiler toolchain, counters in kernel |
| Packaging | systemd units, sysusers.d, tmpfiles.d, `.deb` built with nfpm | nfpm latest | Simple YAML packaging; fits Hearth's installer once Phase 0 finds it |
| Unit tests | `go test` with golden files | n/a | Rule compiler and probes are pure functions |
| Integration tests | network namespaces + `systemd-run --user --scope`, `curl`, `iperf3` | n/a | Real kernel counters without real hardware |
| VM tests | QEMU with a Debian image | Debian 12 and 13 | NetworkManager, GRUB trial boot, apply and revert |
| Lint | golangci-lint, gofmt | latest | Standard Go hygiene |
| CI | GitHub Actions (or Hearth's existing CI) | n/a | Runners allow sudo for namespace tests |
| Target OS | Debian 12 or later with systemd, cgroup v2, NetworkManager, GRUB | primary: Debian 13 (trixie) with GNOME | Each requirement detected at runtime; features degrade with a clear message |

Check the latest stable version of each dependency before pinning.

## 5. Architecture

```
 Browser (127.0.0.1 only; Host/Origin checked; session token + CSRF)
    |
    v
+---------------------------------------------------------------+
| hearth web backend (existing, runs as user, member of group   |
| "hearth")                                                     |
|  modules/hissa: profiles, rules, usage history, screens       |
|  modules/tabib: probe wizard, results, fix catalogue, history |
|  helper client: JSON lines, schema-validated                  |
+-------------+-------------------------------+-----------------+
              | /run/hearth/netd.sock         | /run/hearth/fixd.sock
              | root:hearth 0660              | root:hearth 0660 (socket unit)
              v                               v
+---------------------------+   +--------------------------------+
| hearth-netd (root,        |   | hearth-fixd (root,             |
| CAP_NET_ADMIN + CAP_BPF)  |   | socket-activated, exits after  |
| always on, idle when      |   | 60 s idle)                     |
| unmetered                 |   |  probes (root path argument)   |
|  metered detector (NM)    |   |  restore points                |
|  scope tracker (systemd)  |   |  recipe engine (whitelisted    |
|  nft engine: table inet   |   |  step types, auto undo)        |
|  hissa (only when metered)|   |  boot trial (grub-reboot,      |
|  counters, deferral       |   |  bootctl set-oneshot)          |
+-------------+-------------+   +---------------+----------------+
              |                                 |
              v                                 v
      /var/log/hearth/audit.log (append-only, root:hearth 0640)
                                                |
                        /var/lib/hearth/tabib/restore/*.json
                                                ^
                                                |
                  hearth-tabib CLI (root, from TTY or recovery):
                  status | revert <id> | revert-all | capture
```

The browser only reaches the unprivileged backend. Each root helper takes typed commands over its own socket. The TTY CLI can undo Tabib fixes when nothing else works.

### 5.1 Module boundaries

| Part | Runs as | Lifetime | Job |
|---|---|---|---|
| `hearth` web backend (existing) | user | always | UI, REST/WebSocket API, database, notifications, modes |
| `modules/hissa` in Hearth | user | always | Profiles, rules, usage history, screens, talks to `hearth-netd` |
| hearth-netd | root, `CAP_NET_ADMIN` + `CAP_BPF` only | always on, idle when the network is unmetered | Metered detection, app identification, nftables rules, byte counters, update deferral |
| `modules/tabib` in Hearth | user | always | Probe wizard, results, fix catalogue, history, sharing |
| hearth-fixd | root | socket-activated, exits after 60 s idle | Privileged probes, restore points, apply and revert recipes |
| `hearth-tabib` CLI | root, from TTY | on demand | `status`, `revert <id>`, `revert-all`, `capture`: works when the web UI or desktop does not |

### 5.2 Hearth integration map (filled in Phase 0)

| Item | Plan's assumption | Found in repo (Phase 0 fills) |
|---|---|---|
| Backend user | Unprivileged user, UI served on 127.0.0.1 only | `hearthd` is a systemd **user** service (`/usr/lib/systemd/user/hearthd.service`, enabled `--global`) running as the logged-in desktop user; it listens on 127.0.0.1 only (SECURITY S1, `internal/api`). There is no dedicated service user. Root work already goes through `hearth-broker` (socket-activated, `/run/hearth/broker.sock`, group `hearth`) and polkit. |
| Backend language and framework | Unknown | Go 1.27.5, one module (`github.com/mohammed-w-mosabeh/hearth`), `CGO_ENABLED=0` static binaries; standard `net/http` with Go 1.22+ routing under `/api/v1` (`internal/api`), no framework. Frontend Svelte 5 + Vite + TypeScript embedded with `go:embed` (`web/`). |
| Module or plugin layout | One folder per feature | One Go package per feature under `internal/` (e.g. `internal/docker`, `internal/alerts`, `internal/modes`), each registering its routes on `srv.API` in `cmd/hearthd/main.go`; one Svelte route per page in `web/src/routes/`. No plugin system. The helpers follow this: `internal/helper/{proto,jsonschema,server,audit,client,version}` and `cmd/hearth-{netd,fixd,helperctl}`. |
| Database | Local database, SQLite assumed | SQLite (WAL) through `modernc.org/sqlite` at `$XDG_DATA_HOME/hearth/hearth.db`, mode 0600 (`internal/store`). |
| Migrations tool | Unknown | In-house runner (`internal/store/migrate.go`) over embedded `internal/store/migrations/NNNN_name.sql` files, applied in order at start; latest is `0025`. Hissa and Tabib tables will be new numbered files there, not a separate tool. |
| Settings store | Exists | Yes: `settings` key/JSON table (`store.DB.Setting` / `SetSetting`) plus `config.json` under hearthd's config dir; the Settings page is `web/src/routes/Settings.svelte` backed by `internal/settings` (D-Bus system settings). |
| Event or notification bus (WhatsApp, phone) | Exists | Partly: `internal/alerts` sends alerts to desktop notifications, **ntfy** (phone) and SMTP mail; `internal/automations` reacts to triggers. There is **no WhatsApp channel** and no general pub/sub bus. Hissa and Tabib alerts should go through `internal/alerts`. |
| Modes switcher (study, work, travel) | Exists | Yes (ROADMAP 10.x): `internal/modes` reads user-defined mode TOML files from hearthd's config dir and switches profiles, stacks and automations; there are no built-in study/work/travel modes, the user writes them. Hissa profiles can attach later (Phase 10). |
| Docker module with container inventory | Exists | Yes: `internal/docker` (containers, inspect, logs, stats) and `internal/stacks`; hearthd never touches the Docker socket, every call goes through `hearth-broker`'s allowlist and polkit. |
| Existing hardening (Host/Origin, CSRF, session token, rate limits) | Partly unknown (Phase 2 pentest was done) | All four exist (`internal/api/middleware.go`, SECURITY S1–S3): loopback-only listener; Host allowlist on every request and Origin check on state-changing ones; a per-session bearer key in the `Authorization` header (from a single-use launch token, no cookies), which is also the CSRF defence; token-bucket rate limit (20/s, burst 40) and body limits; strict CSP. Phase 1 added `internal/api/hardening_test.go` covering the spec's cases. |
| Installer or packaging | Unknown | `.deb` built with nfpm (`packaging/nfpm.yaml`, `make deb`) with Debian maintainer scripts in `packaging/scripts/`; the `hearth` group already exists (created by postinstall, nobody added automatically). Integration test: `make itest` installs the .deb in a Debian 13 container with systemd. |
| CI | Unknown | GitHub Actions: `.github/workflows/ci.yml` (`make tools` + `make check` = gofmt, golangci-lint, gosec, go vet, svelte-check, eslint, go test, vitest, govulncheck, npm audit) and `security.yml`; actions pinned by SHA. Phase 1 added a `helpers-root` job with sudo. |

### 5.3 Helper protocol

- Sockets: `/run/hearth/netd.sock` and `/run/hearth/fixd.sock`, owner `root:hearth`, mode `0660`. Only members of the `hearth` group can connect. `/run/hearth` is created by tmpfiles.d as `0750 root:hearth`.
- Each connection is checked with `SO_PEERCRED`; the peer uid and pid go into the audit log.
- Framing: one JSON object per line, UTF-8, at most 64 KiB per line. Unknown commands and unknown fields are rejected (`DisallowUnknownFields`).
- Request: `{"v":1,"id":"<uuid>","cmd":"<Name>","args":{...}}`.
- Response: `{"v":1,"id":"<uuid>","ok":true,"result":{...}}` or `{"v":1,"id":"<uuid>","ok":false,"error":{"code":"<snake_case>","message":"<text>"}}`.
- Events (netd only): after `Subscribe`, the helper pushes `{"v":1,"event":"<Name>","data":{...}}` lines on that connection.
- No command takes a shell string, a path outside a whitelist, or a raw nft or bash snippet.
- Every privileged action is appended to `/var/log/hearth/audit.log` as one JSON line: `ts`, `helper`, `peer_uid`, `peer_pid`, `cmd`, `args` (secrets redacted), `ok`, `error_code`. The backend reads it through group permission and shows it in Hearth.
- Schemas live in `helpers/proto/schema/<Cmd>.json`; Go types are the source and the schema files are generated from them and committed.

### 5.4 Web UI hardening

A local dashboard that controls root helpers is a target for any web page the user opens. All four controls are required before either feature ships:

1. Bind to 127.0.0.1 only, never 0.0.0.0, unless the user turns on remote access with its own auth.
2. Check the `Host` and `Origin` headers on every request, to block DNS rebinding.
3. A random session token created at install, plus CSRF tokens on every state-changing request.
4. Rate limit and confirm-dialog every destructive or boot-level action in the UI.

### 5.5 Resource budget (a release blocker)

| Component | Idle RAM | Idle CPU | Disk writes |
|---|---|---|---|
| `hearth-netd` on an unmetered network | under 15 MB | 0%, event-driven, no polling | none |
| `hearth-netd` on a metered network | under 20 MB | under 0.5% with a 5 s counter poll | one flush per minute and on network change |
| hearth-fixd | 0, not running | 0 | only during probes and fixes |

### 5.6 Hissa design

App identification. On GNOME and KDE every launched app runs in its own systemd scope, so the cgroup path names the app without guessing:

| App kind | cgroup path pattern | App key Hissa stores |
|---|---|---|
| Desktop app | user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-firefox-4211.scope | desktop:firefox |
| Flatpak | .../app-flatpak-org.mozilla.firefox-4211.scope | flatpak:org.mozilla.firefox |
| Snap | .../snap.spotify.spotify-\<uuid\>.scope | snap:spotify |
| System service | `system.slice/apt-daily.service`, `packagekit.service`, `snapd.service` | unit:apt-daily.service |
| Docker container | system.slice/docker-\<id\>.scope | `docker:<container name>` (name from Hearth's Docker module) |
| Terminal command | `.../vte-spawn-<uuid>.scope` or the terminal's own scope | `cmd:<exe name>`, resolved from `/proc/<pid>/exe` |

`hearth-netd` subscribes to systemd's D-Bus `UnitNew` and `UnitRemoved` signals, so it learns about each scope the moment it starts. Traffic that matches no known scope (AppImages started by hand, `sudo` commands) goes to an Unknown bucket. On a metered network the first new connection from unknown traffic is logged through NFLOG; the daemon resolves its owner once through `sock_diag` and `/proc`, then adds a rule for it.

Enforcement engine (nftables first):

- Hissa owns one table, `table inet hissa`, and never touches other tables (ufw, firewalld, Docker). Removing Hissa completely is `nft delete table inet hissa`.
- The table exists only while the current network is metered. On an unmetered network it is deleted and Hissa costs nothing.
- Output chain, per app: `oifname "wlp2s0" socket cgroupv2 level N "<scope path>" ct mark set <app id> counter name "<app>-out" <verdict>`.
- Input chain counts replies by connection mark: `iifname "wlp2s0" ct mark <app id> counter name "<app>-in"`.
- Verdicts: `accept`; `drop`; throttle with `limit rate over <N> kbytes/second drop`.
- The essentials set is always allowed so the user is never locked out.
- Fail mode per profile; default fail-open (if the daemon dies, the table is removed and an alert is sent). A strict profile can choose fail-closed.
- nftables resolves a cgroup path to an id when the rule is added, so rules are added per scope as `UnitNew` arrives and removed on `UnitRemoved`. The engine is behind an `Engine` interface (`Apply(profile)`, `Counters()`, `Teardown()`) so an eBPF `cgroup_skb` backend can replace it later.
- The interface name comes from NetworkManager's active device, never hard-coded.

Metered detection:

- Primary: NetworkManager D-Bus `Metered` on the active device (`yes`, `guess-yes`, `no`, `guess-no`). NetworkManager already guesses yes for Android tethering and mobile broadband.
- Network memory: each network is matched by NetworkManager connection UUID, SSID, BSSID and gateway MAC. The user can force `always metered` or `never metered`.
- Hotspot hints for first-seen networks (Phase 10): iPhone hotspot subnet 172.20.10.0/28, a phone-maker gateway MAC, or a USB tether interface; Hissa then asks once: "Is this a hotspot?"
- When Hissa marks a network metered, it also sets NetworkManager's `connection.metered=yes`.

Counters and flushing: while metered, `hearth-netd` reads kernel counters every 5 s, keeps live totals in memory, emits a `CountersFlush` event to subscribers once a minute and on every network change, and writes the same totals to `/var/lib/hearth/netd/state.json` so a reboot while metered resumes correctly. The backend persists flushes into `hissa_usage` and `hissa_sessions`. The helper never opens a connection to the backend; the backend subscribes. If the backend is down, totals stay in memory and in the state file until it reconnects.

Deferral (Phase 8):

| Source | How Hissa defers it | How Hissa releases it |
|---|---|---|
| unattended-upgrades | NetworkManager metered flag (`Unattended-Upgrade::Skip-Updates-On-Metered-Connections` is on by default) | automatic once unmetered |
| `apt-daily.timer`, `apt-daily-upgrade.timer` | hold the timers while metered, and block `unit:apt-daily*` as a backstop | restart the timers |
| Snap | snap set system refresh.metered=hold | `snap set system refresh.metered=null` and `snap refresh` |
| Flatpak, PackageKit | metered flag, and block the units as a backstop | run `flatpak update -y` if the user enabled it |
| Docker pulls (homelab launcher) | block `unit:docker.service` egress; Hearth's launcher shows "waiting for unmetered" | resume queued pulls |
| Sayl | `Pause` call on Sayl's local API | `Resume` call; optional per-download "wait for unmetered" flag |

Sayl integration contract (to add to Sayl): a Unix socket or D-Bus interface `org.sayl.Queue` with `Pause()`, `Resume()`, `SetRateLimit(kbps)`, `ListActive()`. Hissa calls it; Sayl never needs to know about Hissa.

Browser limit: a browser is one app, so Hissa allows or blocks it as a whole, not per site. Per-site control would need DNS or SNI inspection, which adds a resolver process and privacy concerns. The UI says so next to the browser row.

### 5.7 Tabib design

Safety rules that shape the design:

1. Never edit an existing system file. Every fix is an owned drop-in with a `hearth-tabib` prefix, for example `/etc/modprobe.d/hearth-tabib-sof.conf` or `/etc/default/grub.d/hearth-tabib.cfg`. Undo means deleting the file and re-running its regenerator.
2. Restore point before every fix: a manifest of each file to be created or touched, its hash, owner and mode, plus a copy of the old content. On Btrfs with snapper or Timeshift, also a snapshot.
3. Boot-level fixes are tried once before they are kept. A kernel parameter is first added only to a one-time "Hearth trial" GRUB entry booted with `grub-reboot`. If that boot fails, the next normal boot is the old default with nothing changed. Only after the trial boot passes the verify probe is the parameter promoted to the permanent drop-in. This needs `GRUB_DEFAULT=saved`; Tabib checks it and offers the one-time change. On systemd-boot use `bootctl set-oneshot`.
4. A fix is not done until a probe says so. Each recipe names a verify probe; the result is stored and shown.
5. A way back without the web UI: `sudo hearth-tabib revert-all` from a TTY or recovery mode reverts every applied fix using the restore manifests.
6. Recipes are data, not scripts. Community recipes can only use whitelisted step types. No recipe can run arbitrary shell.
7. Every file write is atomic: write to a temp file in the same directory, fsync, rename, fsync the directory. Assumption: this matters on a machine that loses power often; a cut mid-apply leaves either the old or the new file, and the restore manifest is written before the first change.

Probes (code reads from a root path argument, such as `/sys`, `/proc` or a log source, so tests use captured fixture trees):

| Probe | How | Kind |
|---|---|---|
| Machine fingerprint | DMI from `/sys/class/dmi/id` (vendor, product, version, board, BIOS), CPU, GPU, kernel, Debian release | automatic |
| Sleep and resume | read `/sys/power/mem_sleep` (s2idle or deep); suspend with `rtcwake -m mem -s 30` after the user agrees; after resume read suspend stats and kernel errors from this boot | guided (the laptop sleeps for 30 s) |
| Brightness | list `/sys/class/backlight/*`, flag two competing interfaces, write a value and read `actual_brightness` back; ask the user to press the brightness keys and read key events through evdev | automatic + guided |
| Microphone | record 3 s through PipeWire, compute the level; scan the kernel log for missing audio firmware (SOF) | guided |
| Camera | list V4L2 devices, grab one frame and show it in the UI; detect Intel IPU6 MIPI cameras, which need a different stack | automatic + guided |
| Touchpad | `libinput list-devices`, i2c-hid errors in the kernel log; ask the user to try tap, two-finger scroll and gestures | automatic + guided |
| Fingerprint | match the USB id against the libfprint supported list; check `fprintd`; offer an enroll test | automatic + guided |
| Wi-Fi and Bluetooth | rfkill state, firmware load errors | automatic |
| Battery and thermals | battery health from UPower, temperatures from hwmon | automatic |
| Firmware updates | ask fwupd which BIOS or device firmware updates exist (many laptop bugs are fixed by BIOS) | automatic |

Recipe format (YAML in a git repo; validated against `helpers/internal/fixd/recipes/schema.json`):

```yaml
id: lenovo-ideapad-5-14alc05-mic-sof
version: 3
title: Internal microphone silent
match:
  dmi: { sys_vendor: LENOVO, product_version: "IdeaPad 5 14ALC05" }
  kernel: ">=6.1 <6.8"
  distro: debian>=12
symptom_probe: microphone
risk: system        # user | system | boot
requires: [non-free-firmware]
steps:
  - package_install: firmware-sof-signed
  - modprobe_option: { module: snd_intel_dspcfg, options: "dsp_driver=3" }
verify_probe: microphone
sources: ["Arch Wiki model page", "kernel bug link"]
```

Whitelisted step types, each with an automatic undo:

| Step type | Writes | Undo |
|---|---|---|
| kernel_param | trial GRUB entry, then `/etc/default/grub.d/hearth-tabib.cfg` + `update-grub` | remove the line, `update-grub` |
| modprobe_option | `/etc/modprobe.d/hearth-tabib-*.conf` + `update-initramfs -u` when the module is in the initramfs | delete file, same regenerate |
| `hwdb_entry` (key remaps) | `/etc/udev/hwdb.d/hearth-tabib-*.hwdb` + `systemd-hwdb update` | delete file, update |
| udev_rule | `/etc/udev/rules.d/90-hearth-tabib-*.rules` + reload | delete file, reload |
| libinput_quirk | `/etc/libinput/local-overrides.quirks` section marked with the recipe id | remove the section |
| audio_config | WirePlumber or ALSA UCM drop-in under the Hearth prefix | delete file, restart user audio |
| sysfs_setting | /etc/tmpfiles.d/hearth-tabib-*.conf | delete file |
| service_dropin | `/etc/systemd/system/<unit>.d/hearth-tabib.conf` + daemon-reload | delete file, daemon-reload |
| package_install | official Debian packages only | `apt remove` only if Tabib installed it |

Note: `libinput_quirk` is the one step that writes a section into a shared file rather than its own file; the section is fenced by recipe-id markers and covered by the same restore manifest.

Fix flow in the helper: check match, show the dry-run diff (every file and command), create the restore point, apply the steps, run the verify probe, then keep or revert. A boot-risk recipe stops after apply and asks for the trial reboot.

Community database (Phase 11): a public git repo of recipes reviewed by pull request; CI lints every recipe against the schema and rejects unknown step types; Tabib downloads a signed index (minisign, or the approach fwupd uses for LVFS metadata) and verifies it before use; each recipe shows evidence, not stars (how many machines with this model and kernel range passed the verify probe); sharing is opt-in per report with the exact payload shown first; serial numbers, MAC addresses, hostname and username are removed, and the machine is identified by a salted hash in the style of hw-probe. The database starts with the recipes for Mohammed's own laptop.

### 5.8 Offline and online behaviour

Hissa runs fully offline; it reacts to the network instead of needing it. Tabib's probes, restore points and local recipes work offline. Only the fwupd check, package installs and (later) the signed recipe index need the internet; each fails with a clear message and is retried by the user. Restore manifests live as plain JSON under `/var/lib/hearth/tabib/restore/`, so the TTY CLI can revert even if Hearth's database is broken.

### 5.9 Security model

- The backend never runs as root; helpers accept only typed commands; every privileged action is audited.
- `hearth-netd` has only `CAP_NET_ADMIN` and `CAP_BPF` through its systemd unit's capability bounding set, plus systemd sandboxing (`ProtectSystem=strict`, `ProtectHome=yes`, `NoNewPrivileges=yes`, `ReadWritePaths=/var/lib/hearth/netd /var/log/hearth /run/hearth`). Assumption: resolving `/proc/<pid>/exe` of other users' processes may need `CAP_SYS_PTRACE`; measure in Phase 2 and add it only if the Unknown bucket cannot be resolved without it.
- `hearth-fixd` needs broad root to write drop-ins and run regenerators, so its protection is the command whitelist, the step-type whitelist, path whitelists per step type, and the dry-run diff. It is not resident.
- UI hardening from section 5.4 is a hard gate for Phase 2 onwards.
- Optional later: Polkit for boot-risk `ApplyRecipe`.

## 6. Repository layout

Paths are inside the existing Hearth repo. `modules/hissa` and `modules/tabib` follow Hearth's real module layout found in Phase 0; the names below are the plan's.

```
<hearth repo>/
  docs/specs/
    hissa-tabib.md             # this spec
  helpers/                     # Go module for the root helpers and the TTY CLI
    go.mod
    cmd/
      hearth-netd/             # network helper main
      hearth-fixd/             # fix helper main (socket-activated)
      hearth-tabib/            # TTY CLI: status, revert, revert-all, capture
      hearth-helperctl/        # dev tool: send one typed command to a helper and print the reply
    internal/
      proto/                   # envelope, command and event types, codec, schema generation
      server/                  # socket server, SO_PEERCRED, dispatch, limits, timeouts
      audit/                   # append-only JSON-lines audit writer
      sysroot/                 # root-path abstraction (/sys, /proc, logs) for fixtures
      netd/
        metered/               # NetworkManager watcher, network memory
        scopes/                # systemd UnitNew/UnitRemoved tracker, app key mapping
        engine/                # Engine interface; nft/ implementation; rule compiler
        counters/              # 5 s poll, flush, state.json
        defer/                 # apt, snap, flatpak, docker, sayl deferral (Phase 8)
      fixd/
        probes/                # one package per probe
        restore/               # manifests, backups, atomic writes, revert
        recipes/               # schema.json, loader, matcher
        steps/                 # one file per whitelisted step type with apply and undo
        boot/                  # grub-reboot and bootctl one-shot trial flow (Phase 9)
    proto/schema/              # generated JSON Schema per command (committed)
    tests/
      netns/                   # namespace integration tests (need sudo)
      vm/                      # QEMU Debian VM tests (NetworkManager, GRUB trial, apply/revert)
    testdata/
      golden/                  # nft rule compiler golden files
      sysroots/                # captured /sys and log trees from real laptops
  packaging/
    systemd/                   # hearth-netd.service, hearth-fixd.socket, hearth-fixd.service
    sysusers.d/hearth.conf     # group hearth
    tmpfiles.d/hearth.conf     # /run/hearth, /var/lib/hearth, /var/log/hearth
    logrotate/hearth           # audit log rotation
    nfpm.yaml                  # .deb for the helpers (or merged into Hearth's installer)
  modules/
    hissa/                     # Hearth module: API routes, DB migrations, UI screens, helper client use
    tabib/                     # Hearth module: API routes, DB migrations, UI screens, helper client use
  recipes/                     # local recipes for Mohammed's laptop (Phase 7), same schema as the future community repo
```

## 7. Data model

Hearth-side tables, written as SQLite DDL because SQLite is assumed. Map them to Hearth's real database and migrations tool in Phase 0. Create each table in the phase that first needs it (shown in comments).

```sql
-- Hissa (Phase 2 creates apps, usage, sessions, networks; Phase 4 profiles
-- and rules; Phase 5 events; Phase 8 deferred)

CREATE TABLE hissa_profiles (
  id             INTEGER PRIMARY KEY,
  name           TEXT NOT NULL UNIQUE,              -- Hotspot strict, Travel, Home
  default_action TEXT NOT NULL CHECK (default_action IN ('allow','block')),
  fail_mode      TEXT NOT NULL DEFAULT 'open' CHECK (fail_mode IN ('open','closed')),
  defer_updates  INTEGER NOT NULL DEFAULT 1 CHECK (defer_updates IN (0,1))
);

CREATE TABLE hissa_networks (
  id              INTEGER PRIMARY KEY,
  nm_uuid         TEXT,
  ssid            TEXT,
  bssid           TEXT,
  gateway_mac     TEXT,
  kind            TEXT NOT NULL CHECK (kind IN ('wifi','ethernet','usb-tether','mobile')),
  metered_policy  TEXT NOT NULL DEFAULT 'auto' CHECK (metered_policy IN ('auto','always','never')),
  profile_id      INTEGER REFERENCES hissa_profiles(id),
  cycle_cap_mb    INTEGER,
  cycle_start_day INTEGER CHECK (cycle_start_day BETWEEN 1 AND 31),
  UNIQUE (nm_uuid)
);

CREATE TABLE hissa_apps (
  id            INTEGER PRIMARY KEY,
  app_key       TEXT NOT NULL UNIQUE,              -- desktop:firefox, flatpak:..., unit:..., docker:..., cmd:...
  kind          TEXT NOT NULL CHECK (kind IN ('desktop','flatpak','snap','unit','docker','cmd','unknown')),
  display_name  TEXT NOT NULL,
  icon          TEXT,
  first_seen_at TEXT NOT NULL                      -- ISO 8601
);

CREATE TABLE hissa_rules (
  profile_id     INTEGER NOT NULL REFERENCES hissa_profiles(id) ON DELETE CASCADE,
  app_id         INTEGER NOT NULL REFERENCES hissa_apps(id) ON DELETE CASCADE,
  action         TEXT NOT NULL CHECK (action IN ('allow','block','throttle')),
  rate_kbps      INTEGER,
  cap_session_mb INTEGER,
  cap_day_mb     INTEGER,
  cap_cycle_mb   INTEGER,
  PRIMARY KEY (profile_id, app_id),
  CHECK (action <> 'throttle' OR rate_kbps IS NOT NULL)
);

CREATE TABLE hissa_usage (
  day        TEXT NOT NULL,                        -- YYYY-MM-DD, local time
  network_id INTEGER NOT NULL REFERENCES hissa_networks(id),
  app_id     INTEGER NOT NULL REFERENCES hissa_apps(id),
  bytes_in   INTEGER NOT NULL DEFAULT 0,
  bytes_out  INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, network_id, app_id)
);

CREATE TABLE hissa_sessions (
  id          INTEGER PRIMARY KEY,
  network_id  INTEGER NOT NULL REFERENCES hissa_networks(id),
  started_at  TEXT NOT NULL,
  ended_at    TEXT,
  bytes_total INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX hissa_sessions_network ON hissa_sessions(network_id, started_at);

CREATE TABLE hissa_events (
  id         INTEGER PRIMARY KEY,
  ts         TEXT NOT NULL,
  type       TEXT NOT NULL CHECK (type IN ('cap_near','cap_reached','unknown_app','network_switch','deferred','released')),
  app_id     INTEGER REFERENCES hissa_apps(id),
  network_id INTEGER REFERENCES hissa_networks(id),
  detail     TEXT                                  -- JSON
);
CREATE INDEX hissa_events_ts ON hissa_events(ts);

CREATE TABLE hissa_deferred (
  id         INTEGER PRIMARY KEY,
  source     TEXT NOT NULL CHECK (source IN ('apt','snap','flatpak','docker','sayl')),
  ref        TEXT NOT NULL,
  state      TEXT NOT NULL CHECK (state IN ('waiting','released')),
  created_at TEXT NOT NULL
);

-- Tabib (Phase 3 creates machines, runs, results; Phase 7 recipes, fixes,
-- restore points; Phase 11 reports)

CREATE TABLE tabib_machines (
  id              INTEGER PRIMARY KEY,
  machine_hash    TEXT NOT NULL UNIQUE,            -- salted hash, never a serial number
  sys_vendor      TEXT,
  product_name    TEXT,
  product_version TEXT,
  board_name      TEXT,
  bios_version    TEXT,
  cpu             TEXT,
  gpus            TEXT,                            -- JSON array
  captured_at     TEXT NOT NULL
);

CREATE TABLE tabib_runs (
  id          INTEGER PRIMARY KEY,
  machine_id  INTEGER NOT NULL REFERENCES tabib_machines(id),
  kernel      TEXT NOT NULL,
  started_at  TEXT NOT NULL,
  finished_at TEXT
);

CREATE TABLE tabib_results (
  run_id    INTEGER NOT NULL REFERENCES tabib_runs(id) ON DELETE CASCADE,
  probe_key TEXT NOT NULL,
  status    TEXT NOT NULL CHECK (status IN ('pass','fail','partial','skipped','needs_user')),
  evidence  TEXT NOT NULL,                         -- JSON
  log_ref   TEXT,
  PRIMARY KEY (run_id, probe_key)
);

CREATE TABLE tabib_recipes (
  id            TEXT NOT NULL,
  version       INTEGER NOT NULL,
  title         TEXT NOT NULL,
  match         TEXT NOT NULL,                     -- JSON
  risk          TEXT NOT NULL CHECK (risk IN ('user','system','boot')),
  steps         TEXT NOT NULL,                     -- JSON
  verify_probe  TEXT NOT NULL,
  sha256        TEXT NOT NULL,
  index_version TEXT,                              -- NULL for local recipes
  PRIMARY KEY (id, version)
);

CREATE TABLE tabib_restore_points (
  id         INTEGER PRIMARY KEY,
  created_at TEXT NOT NULL,
  kind       TEXT NOT NULL CHECK (kind IN ('files','snapper','timeshift')),
  manifest   TEXT NOT NULL                         -- JSON, mirrors the file under /var/lib/hearth/tabib/restore/
);

CREATE TABLE tabib_fixes (
  id               INTEGER PRIMARY KEY,
  recipe_id        TEXT NOT NULL,
  recipe_version   INTEGER NOT NULL,
  restore_point_id INTEGER NOT NULL REFERENCES tabib_restore_points(id),
  state            TEXT NOT NULL CHECK (state IN ('trial','applied','verified','reverted','failed')),
  applied_at       TEXT NOT NULL,
  verify_result    TEXT,                           -- JSON
  FOREIGN KEY (recipe_id, recipe_version) REFERENCES tabib_recipes(id, version)
);

CREATE TABLE tabib_reports (
  id           INTEGER PRIMARY KEY,
  run_id       INTEGER NOT NULL REFERENCES tabib_runs(id),
  shared_at    TEXT NOT NULL,
  payload_hash TEXT NOT NULL
);
```

Helper-side files (owned by root, not in Hearth's database):

```
/var/lib/hearth/netd/state.json
  { "network": {"nm_uuid": "...", "metered": true, "since": "<ts>"},
    "session_started_at": "<ts>",
    "counters": { "<app_key>": {"in": 0, "out": 0} } }

/var/lib/hearth/tabib/restore/<restore_point_id>.json
  { "id": 12, "created_at": "<ts>", "fix_id": 7, "recipe": "lenovo-...-mic-sof@3",
    "entries": [
      { "path": "/etc/modprobe.d/hearth-tabib-sof.conf", "existed": false,
        "sha256_before": null, "backup_ref": null, "mode": "0644", "owner": "root:root" }
    ],
    "packages_installed": ["firmware-sof-signed"],
    "regenerators": ["update-initramfs -u"] }

/var/lib/hearth/tabib/backups/<sha256>      # old content, content-addressed
/var/log/hearth/audit.log                   # JSON lines, root:hearth 0640
```

## 8. APIs and integrations

### 8.1 Internal API

Helper IPC commands (auth: socket group `hearth` + `SO_PEERCRED`, logged):

| Command | Helper | Purpose | Phase |
|---|---|---|---|
| Ping | both | Health check, returns helper version and protocol version | 1 |
| GetStatus | netd | Current network, metered state, Hissa paused or active, table present | 2 |
| ListApps | netd | Known app keys with live counters | 2 |
| Subscribe | netd | Stream `CountersFlush`, `NetworkChanged`, `UnitSeen`, `CapEvent` events | 2 |
| SetNetworkPolicy | netd | `auto`, `always` or `never` metered for a network | 2 |
| SetProfile | netd | Apply a profile (rules, essentials, fail mode) to the current network | 4 |
| SetRule | netd | Change one app's action, rate or caps | 4 |
| `PauseHissa` / `ResumeHissa` | netd | One-click pause: tear down the table, keep counting off | 4 |
| GetMachine | fixd | Machine fingerprint | 3 |
| RunProbe | fixd | Run one probe by key; guided probes take a `step` argument | 3 |
| DryRunRecipe | fixd | Return every file and command a recipe would write or run | 7 |
| CreateRestorePoint | fixd | Manifest and backups for a recipe's targets | 7 |
| ApplyRecipe | fixd | Apply after restore point; returns verify result or "trial reboot needed" | 7 |
| Revert | fixd | Revert one fix by id | 7 |
| ListFixes | fixd | Fixes and restore points with state | 7 |

Hearth REST endpoints (auth: Hearth session token, plus CSRF on state-changing calls; adapt paths to Hearth's router conventions in Phase 0):

| Method | Path | Purpose | Phase |
|---|---|---|---|
| GET | /api/helpers/status | Ping results for both helpers | 1 |
| GET | /api/audit?limit= | Recent audit log entries | 1 |
| GET | /api/hissa/status | Status strip data | 2 |
| GET | /api/hissa/apps | Apps screen rows with session and today MB | 2 |
| GET/PUT | /api/hissa/networks/{id} | Network policy, profile, cycle cap | 2, 4 |
| GET/POST/PUT | /api/hissa/profiles | Profiles and rules | 4 |
| POST | `/api/hissa/pause`, `/api/hissa/resume` | Pause or resume Hissa (confirm dialog) | 4 |
| GET/POST | /api/hissa/deferred | Waiting queue, "run now anyway" | 8 |
| WS | /api/hissa/live | Live counters for the UI | 2 |
| GET | /api/tabib/machine | Machine card | 3 |
| POST | /api/tabib/runs | Start a probe run | 3 |
| GET | /api/tabib/runs/{id} | Results with evidence | 3 |
| GET | /api/tabib/recipes?match=current | Fixes for this model | 7 |
| POST | /api/tabib/recipes/{id}/dry-run | Diff before apply | 7 |
| POST | /api/tabib/fixes | Apply (confirm dialog, rate limited) | 7 |
| POST | /api/tabib/fixes/{id}/revert | Revert | 7 |

TTY CLI (`hearth-tabib`, root): `status`, `revert <id>`, `revert-all`, `capture [--out dir]`.

### 8.2 External integrations

| Integration | Used for | Licence / terms / cost note |
|---|---|---|
| systemd (D-Bus, cgroups, socket activation, timers) | App identity, helper lifecycle, apt timers | Part of Debian |
| NetworkManager (D-Bus) | Metered state, `connection.metered`, active device | Part of Debian; missing NM degrades with a message |
| nftables (netlink) | Counting and enforcement | Kernel feature |
| vnStat | Cross-check of interface totals | Debian package; optional |
| unattended-upgrades, apt timers, Snap, Flatpak, PackageKit | Deferral | System tools |
| Docker Engine + Hearth's Docker module | Container names and pull deferral | Existing in Hearth (assumed) |
| Sayl `org.sayl.Queue` | Pause, resume, rate limit downloads | To be added to Sayl; whether it has a control API is an open question |
| Hearth notification bus | Desktop and WhatsApp or phone alerts | Existing in Hearth (assumed) |
| fwupd / LVFS | Firmware update check; model for signed recipe metadata | System service |
| GRUB (`grub-reboot`, `update-grub`) / systemd-boot (`bootctl set-oneshot`) | Trial boots | Part of Debian; GRUB needs `GRUB_DEFAULT=saved` |
| PipeWire, V4L2, libinput, evdev, libfprint/fprintd, UPower, hwmon, rfkill | Probes | System components |
| snapper / Timeshift | Optional snapshots before fixes | Used only if present |
| Arch Wiki laptop pages, kernel bug trackers | Recipe sources, linked per recipe | Content under the source sites' terms; recipes link, they do not copy |
| minisign | Signed recipe index (Phase 11) | Assumption: permissive licence; check before use |

No non-commercial licences are involved.

## 9. Milestones

### Phase 0: Repo tooling and Hearth discovery

**Goal:** the Go helpers module builds and tests in Hearth's CI, and the Hearth integration map is filled from the real code.

**Tasks:**

- [x] Read Hearth's codebase and fill the table in section 5.2 (stack, DB, migrations, module layout, settings, notification bus, modes, Docker module, existing hardening, installer, CI).
- [x] If any plan assumption is wrong, write the adjustment under section 11 "Assumptions" and adapt only glue; do not change module boundaries or the helper protocol.
- [x] Create `helpers/` Go module (Go 1.24+), `gofmt`, golangci-lint config. (Adapted: packages in Hearth's single module under `internal/helper/` and `cmd/`, covered by the existing gofmt and golangci-lint config; see section 11.)
- [x] Add CI jobs (in Hearth's existing CI, or a new GitHub Actions workflow): `go vet`, golangci-lint, `go test ./...`, and a `sudo` job slot for namespace tests.
- [x] Add `packaging/` skeleton (systemd, sysusers.d, tmpfiles.d, logrotate, nfpm.yaml) without installing anything.
- [x] Merge this spec's CLAUDE.md section into Hearth's CLAUDE.md.

**Acceptance criteria:**

- Section 5.2 has no empty "Found in repo" cell (write "not present" where something does not exist).
- `cd helpers && go test ./...` and golangci-lint pass in CI.
- Hearth's existing tests still pass.

**Tests:** one placeholder Go test per package; Hearth's existing suite unchanged and green.

### Phase 1: S0 shared privileged-helper foundation

**Goal:** Hearth can call `Ping` on both helpers through typed sockets, every call is audited, and the UI refuses cross-origin requests.

**Tasks:**

- [x] `internal/proto`: envelope, `Ping` request and response types, error codes, codec with 64 KiB line limit and `DisallowUnknownFields`; generator for `helpers/proto/schema/*.json`.
- [x] `internal/server`: Unix socket server, `SO_PEERCRED` capture, per-connection read deadline, dispatch table of allowed commands only, graceful shutdown.
- [x] `internal/audit`: append-only JSON-lines writer (`O_APPEND`, fsync per entry), redaction hook.
- [x] `cmd/hearth-netd`: creates `/run/hearth/netd.sock`, chowns `root:hearth`, mode `0660`, serves `Ping`; idle (no polling) otherwise.
- [x] `cmd/hearth-fixd`: receives its socket from systemd (socket activation), serves `Ping`, exits after 60 s with no connection.
- [x] `cmd/hearth-helperctl`: `hearth-helperctl netd Ping`, `hearth-helperctl fixd Ping`.
- [x] `packaging/systemd/hearth-netd.service` (capability bounding set `CAP_NET_ADMIN CAP_BPF`, sandboxing from section 5.9), `hearth-fixd.socket` (`SocketGroup=hearth`, `SocketMode=0660`), `hearth-fixd.service`; sysusers.d group `hearth`; tmpfiles.d for `/run/hearth` (`0750 root:hearth`), `/var/lib/hearth`, `/var/log/hearth`; logrotate for the audit log; nfpm config that adds Hearth's service user to `hearth` on install. (Adapted: there is no service user; nobody is added automatically, see section 11.)
- [x] Hearth-side helper client in Hearth's language: connect, send, validate replies against the generated schemas, timeouts, reconnect. (One connection per call, so every call reconnects.)
- [x] `GET /api/helpers/status` and a small "Helpers" panel in Hearth's settings showing both Ping results and recent audit entries (`GET /api/audit`). (As `GET /api/v1/helpers/status` and `GET /api/v1/helpers/audit`, see section 11.)
- [x] Web UI hardening: add whichever of the four controls in section 5.4 Phase 0 found missing; keep the ones that exist and add tests for all four.

**Acceptance criteria:**

- With both units installed in a Debian VM or on the dev machine, the Helpers panel shows `ok` for both helpers.
- `hearth-fixd` is not running before the first call, starts on `Ping`, and exits about 60 s after the last connection.
- A user not in group `hearth` gets permission denied on both sockets.
- An unknown command, an unknown field, or a line over 64 KiB is rejected with a typed error and audited.
- Every `Ping` from Hearth appears in `/var/log/hearth/audit.log` with peer uid and pid.
- A state-changing request to Hearth with `Origin: http://evil.example` is refused; a request with `Host: evil.example` (DNS rebinding) is refused; a state-changing request without a valid CSRF token is refused.
- Hearth is reachable on 127.0.0.1 and not on the LAN address.
- `hearth-netd` idle RSS is under 15 MB and idle CPU is 0% over a 60 s sample.

**Tests:**

- Go unit: codec (valid, unknown command, unknown field, oversize line, malformed JSON), dispatch whitelist, audit writer (append-only, one line per call, redaction), schema generation is up to date (CI fails on drift).
- Go integration: server on a temp socket with a client, including permission checks with a second uid where CI allows; `hearth-fixd` idle exit with `systemd-socket-activate` in the sudo job.
- Hearth backend: tests for Host, Origin, CSRF and loopback bind in Hearth's test framework.
- Resource check: script that measures `hearth-netd` RSS and CPU and fails above the budget.

### Phase 2: H1 read-only meter

**Goal:** on the phone hotspot, Hissa shows trustworthy per-app usage without blocking anything.

**Tasks:**

- [x] Metered detector (NetworkManager D-Bus), network memory, `SetNetworkPolicy`.
- [x] Scope tracker on `UnitNew` / `UnitRemoved` with the app key mapping from section 5.6; Unknown bucket with NFLOG first contact and `sock_diag` + `/proc` resolution.
- [x] nft rule compiler (counting only, every verdict `accept`) with golden tests; table created when metered, deleted when unmetered.
- [x] Counters: 5 s poll while metered, `CountersFlush` each minute and on network change, `state.json`.
- [x] `GetStatus`, `ListApps`, `Subscribe`.
- [x] Hearth: migrations for `hissa_networks`, `hissa_apps`, `hissa_usage`, `hissa_sessions`; status strip; Apps screen with sparklines; Docker names from Hearth's Docker module.

Done 2026-12-21 with the adjustments in section 11 ("Adjustments found in Phase 2"): cgroup inotify instead of `UnitNew`/`UnitRemoved`, per-cgroup rules and `/proc/<pid>/comm` instead of NFLOG and `sock_diag`. The 5% check passes in the namespace test against the interface's own counters; the check on the real hotspot against vnStat is the owner's. Not yet tested: a real NetworkManager (tests fake it), netd metering inside its systemd sandbox, and metered RSS and CPU during a busy download (only the poll cost with 200 scopes was measured).

**Acceptance criteria:** on the phone hotspot, the sum of per-app MB matches vnStat's interface total within 5%, and idle cost meets the resource budget; on an unmetered network, `nft list tables` shows no `inet hissa`.

**Tests:** rule compiler golden files; namespace tests (veth pair as metered interface, apps via `systemd-run --user --scope`, traffic from `curl` and `iperf3`, counter assertions); resource test with 200 scopes and a busy download; real-world check on the hotspot.

### Phase 3: T1 read-only diagnosis

**Goal:** a full automatic diagnosis of Mohammed's laptop, after which the helper exits.

**Tasks:**

- [x] `internal/sysroot` root-path abstraction.
- [x] Machine fingerprint and all automatic probes from section 5.7; fwupd check.
- [x] `hearth-tabib capture` writing sysfs and log snapshots to `testdata/sysroots/<model>/`.
- [x] `GetMachine`, `RunProbe`.
- [x] Hearth: migrations for `tabib_machines`, `tabib_runs`, `tabib_results`; Machine card and Results screens.

**Acceptance criteria:** a full automatic run finishes and `hearth-fixd` exits afterwards; every probe returns a status and evidence.

**Tests:** every probe runs in CI against captured fixture trees.

### Phase 4: H2 allow and block by profile

**Goal:** on the hotspot only allowed apps connect.

**Tasks:** profiles and rules (`SetProfile`, `SetRule`), essentials set, fail-open teardown, fail-closed option, pause and resume, Unknown bucket rules, Networks and profiles screen; migrations for `hissa_profiles`, `hissa_rules`.

**Acceptance criteria:** on the hotspot only allowed apps connect; killing the daemon removes the table and restores full access; essentials keep working under a block-all profile.

**Tests:** golden files for every verdict; namespace tests for block and allow; failure test (kill the daemon mid-session, check fail-open); integration test with Docker and ufw enabled.

### Phase 5: H3 caps, throttling and alerts

**Goal:** caps and throttles enforced, with alerts.

**Tasks:** session, day and cycle caps; throttle verdict; burn-rate forecast; notifications through Hearth's bus; unknown-app prompt; `hissa_events` migration.

**Acceptance criteria:** an app hitting a 50 MB test cap is blocked within one poll and an alert arrives on the phone.

**Tests:** namespace cap and throttle tests with `iperf3`; forecast unit tests; reboot-while-metered test restores state.

### Phase 6: T2 guided probes

**Goal:** each guided probe gives pass or fail with evidence on Mohammed's laptop.

**Tasks:** sleep and resume, microphone, camera frame, brightness keys, touchpad, fingerprint; Diagnose wizard with clear prompts ("Press brightness up now", "Say something for 3 seconds").

Done 2026-12-21 with the adjustments in section 11 ("Adjustments found in Phase 6"). The run on the owner's laptop is still to come.

**Acceptance criteria:** each guided probe gives pass or fail with evidence on his laptop.

**Tests:** fixture tests for the non-interactive parts; manual matrix on his laptop.

### Phase 7: T3 fix engine without boot-level steps

**Goal:** safe apply, verify and revert for every step type except `kernel_param`.

**Tasks:** step types with apply and undo; recipe schema and loader; matcher; `DryRunRecipe`; restore points with atomic writes; `ApplyRecipe`, `Revert`, `ListFixes`; TTY CLI `status`, `revert`, `revert-all`; local recipes for his model; migrations for `tabib_recipes`, `tabib_fixes`, `tabib_restore_points`; Fixes, Apply flow, History and restore points screens.

Done 2026-12-22 with the adjustments in section 11 ("Adjustments found in Phase 7").

**Acceptance criteria:** apply then revert leaves every touched path byte-identical to before (hash check); `revert-all` from a TTY works with Hearth stopped.

**Tests:** apply and revert in disposable VMs per step type, comparing file hashes and package lists with the snapshot; recipe schema tests.

### Phase 8: H4 deferral

**Goal:** connecting to the hotspot holds every source; home Wi-Fi releases them.

**Tasks:** deferral per source from section 5.6; `hissa_deferred` migration; Waiting for unmetered screen; Sayl `org.sayl.Queue` change in Sayl.

**Acceptance criteria:** connecting to the hotspot holds every source; switching to home Wi-Fi releases them all.

**Tests:** VM tests flipping NetworkManager's metered property and checking hold and release.

Done 2026-12-22 with the adjustments in section 11 ("Adjustments found in Phase 8"). The Sayl side of `org.sayl.Queue` is open: Sayl is another repository.

### Phase 9: T4 boot-level fixes

**Goal:** kernel parameters can never leave the machine unbootable.

**Tasks:** `kernel_param` step; trial-boot flow through GRUB (`GRUB_DEFAULT=saved` check and offer) and systemd-boot one-shot; promotion after a passing verify; kernel regression watch.

**Acceptance criteria:** in a VM, a deliberately broken trial parameter fails once and the next boot comes back unchanged.

**Tests:** trial-boot VM test with a parameter known to break boot.

Done 2026-12-22 with the adjustments in section 11 ("Adjustments found in Phase 9").

### Phase 10: H5 polish

**Goal:** smarter detection and integration.

**Tasks:** hotspot fingerprinting; modes integration; History screen; eBPF backend only if Phases 2-8 measurements show nftables rule churn costs too much.

**Acceptance criteria:** a first-seen iPhone hotspot triggers the "Is this a hotspot?" prompt; travel mode applies the strict profile, holds updates and pauses heavy containers in one switch.

**Tests:** fingerprint unit tests; VM test for modes.

Done 2026-12-25 with the adjustments in section 11 ("Adjustments found in Phase 10"). A real phone's hotspot is still to be seen by the owner.

### Phase 11: T5 community database (Later)

**Goal:** recipes from a signed public index.

**Tasks:** recipe repo with CI schema linter; signed index; evidence counts; opt-in sharing with payload preview and anonymisation; model profile page.

**Acceptance criteria:** a recipe from the signed index installs and verifies on a second machine.

**Tests:** linter tests; signature verification tests including a tampered index.

## 10. Non-goals

- Per-site control inside a browser (needs DNS or SNI inspection; privacy concerns).
- Running the Hearth web backend as root, or a single root helper doing both jobs.
- Editing existing system files in place (except the fenced `libinput_quirk` section).
- Arbitrary shell in recipes.
- Proprietary or third-party packages in `package_install`; official Debian packages only.
- Non-systemd or cgroup v1 systems (detected and reported, not supported).
- Windows or macOS support.
- Building Sayl's control API inside Hearth; it belongs in Sayl.

## 11. Risks, assumptions and open questions

| Risk | Impact | Mitigation / early test |
|---|---|---|
| Hissa blocks something essential | User loses internet on the hotspot | Essentials set always allowed; fail-open default; one-click "pause Hissa"; stopping `hearth-netd` as the documented escape (see "Adjustments found in Phase 4") |
| Traffic not tied to an app (terminal, sudo, AppImage) | Wrong totals, unfair blocks | Unknown bucket shown openly; NFLOG first-contact lookup; per-exe rules for `cmd:` apps |
| VPN on top of a metered network | All traffic shows as the VPN app | Count on the physical interface; the UI explains that a VPN hides per-app detail |
| Conflict with ufw, firewalld or Docker rules | Broken networking | Own `inet hissa` table only, never flush others; integration test with Docker and ufw enabled |
| A Tabib fix stops the laptop booting | Machine unusable | Trial boot for every boot-level step; drop-ins only; TTY `revert-all`; boot fixes come last (Phase 9) |
| Malicious or careless community recipe | System damage | Declarative step types only; PR review; CI linter; signed index; dry-run diff before apply |
| Fix works on one kernel and breaks on the next | Regression after upgrade | Kernel ranges in every recipe; kernel regression watch re-runs probes after upgrades |
| Privacy leak in shared reports | Personal data exposed | Opt-in per report; payload preview; serials, MACs, hostname and username removed; salted machine hash |
| Local web UI abused by a malicious web page | Root actions triggered remotely | Phase 1 hardening required before either feature ships; typed helper commands; audit log |
| Resource creep | Hearth stops being light | Resource budget is a release check in CI (RSS and CPU measured in the VM test) |
| nftables rule churn with many scopes | CPU cost | Measured in Phase 2: 200 scopes install in batches, and a minute of polls costs about 20 ms CPU; eBPF backend behind the same interface only if needed |
| Power cut during apply | Half-applied fix | Restore manifest written first; atomic writes; `revert-all` works from the manifest |
| Hearth's real stack differs from the assumptions | Glue rework | Phase 0 fills the integration map before any glue; protocol is language-neutral |
| `/proc/<pid>/exe` unreadable without `CAP_SYS_PTRACE` | Unknown traffic stays unresolved | Resolved in Phase 2: names come from `/proc/<pid>/comm`, which needs no capability |
| Modes switcher or Docker module not built yet | Phase 10 integration blocked | Phase 0 records it; integration waits for Hearth's own phases |

Assumptions

- Hearth backend runs as an unprivileged user and serves the UI on 127.0.0.1 only.
- Hearth already has a module or plugin layout per feature, a settings store, an event or notification bus (WhatsApp, phone), and the modes switcher (study, work, travel).
- Hearth stores state in a local database; SQLite is assumed.
- The target is Debian 12 or later with systemd, cgroup v2, NetworkManager and GRUB; each is detected at runtime and features degrade with a clear message.
- Assumption: Hearth's service user can be added to a new `hearth` group by the installer.
- Assumption: GitHub Actions runners allow the `sudo` namespace tests; VM tests may need a self-hosted runner or nested virtualisation.
- Competitor features were named from product knowledge and earlier research, not re-checked online on 2026-12-10.

Adjustments found in Phase 0 (2026-12-21; glue only, module boundaries and the helper protocol unchanged)

- **One Go module, not `helpers/`.** Hearth is a single Go module with `cmd/` and `internal/`. The helpers live in it instead of a separate `helpers/` module: `internal/helper/proto` (envelope, codes, codec, command list), `internal/helper/jsonschema` (the small schema subset used for generation and validation), `internal/helper/server`, `internal/helper/audit`, `internal/helper/client` (Hearth side), `cmd/hearth-netd`, `cmd/hearth-fixd`, `cmd/hearth-helperctl`. Schemas are generated to `internal/helper/proto/schema/*.json` (`go generate ./internal/helper/proto`) and embedded, so the Hearth-side client validates against exactly the committed files. Same CI, same `make check`, no second `go.mod`.
- **Go version:** the repo pins Go 1.27.5 (the spec's "1.24+" is met).
- **No service user.** `hearthd` runs as the desktop user (systemd user service). The installer therefore does not add any user to `hearth`: membership grants root-backed actions (broker, helpers), so joining stays the administrator's decision, as it already is for `hearth-broker` (SECURITY S11). The postinstall message says how. `sysusers.d/hearth.conf` only declares the group.
- **CSRF token = session bearer key.** Hearth uses no cookies; every API call carries a per-session key in the `Authorization` header that a cross-site page cannot read or send, so it is the CSRF token. Phase 1 tests a missing, wrong, query-string and cross-site key instead of adding a second token.
- **Endpoint names:** Hearth's API lives under `/api/v1` and already has a database-backed audit (`audit_log`) for hearthd's own actions, so the endpoints are `GET /api/v1/helpers/status` and `GET /api/v1/helpers/audit?limit=N` (reads `/var/log/hearth/audit.log`), not `/api/helpers/status` and `/api/audit`.
- **Three audit trails stay separate:** hearthd's `audit_log` table, `hearth-broker`'s `/var/lib/hearth/audit.jsonl` (root 0600) and the helpers' `/var/log/hearth/audit.log` (root:hearth 0640, as this spec says).
- **`/run/hearth` is shared** with `hearth-broker.sock` (0660 root:hearth) and `hearth-pathcheck.sock` (0600 root). tmpfiles.d makes the folder `0750 root:hearth` as specified; the socket units keep `DirectoryMode=0755` only as a fallback, because a socket unit that created it first would make it `root:root 0750` and lock the group out. The sockets' own modes decide access either way.
- **`hearth-netd` runs `User=root`, `Group=hearth`** with `UMask=0117`: the unit's `SystemCallFilter=~@privileged` forbids `chown`, so the socket gets its group from the process instead of a `chown` call. The code still chowns when the group differs (outside systemd).
- **Notifications:** Hearth has desktop, ntfy and SMTP channels; there is no WhatsApp channel. Hissa and Tabib alerts go through `internal/alerts` (ntfy reaches the phone).
- **Modes exist** (`internal/modes`), but as user-written files, not fixed study/work/travel modes.
- **Docker module exists** and works only through `hearth-broker`.
- **Charts:** Hearth already uses uPlot; the merged CLAUDE.md says "use the chart code Hearth already has; add no chart library" instead of "inline SVG sparklines".
- **CI sudo slot:** GitHub-hosted runners allow `sudo`; the `helpers-root` job runs `test/helpers/root.sh` (socket modes, a second uid, `SO_PEERCRED`, audit lines, `hearth-fixd` idle exit under `systemd-socket-activate`) and the `hearth-netd` resource check. It uses the stock `daemon` and `nobody` accounts, so it creates no users or groups.

Adjustments found in Phase 2 (2026-12-21)

- **Scopes come from cgroup2 with inotify, not from systemd's `UnitNew`/`UnitRemoved`.** Desktop app scopes live in each user's own systemd manager, which the system bus does not carry, so netd watches the cgroup2 tree instead (fsnotify; only while metered, so still no polling while unmetered). The app key mapping of section 5.6 is applied to the cgroup path (`internal/helper/netd/appkey.go`, fuzzed).
- **Every cgroup gets a counting rule, so nothing needs NFLOG or `sock_diag`.** A scope whose path names no app (terminal tabs, `session-N.scope`, `run-*.service`) is counted from its first packet and named once it has traffic, after its youngest non-shell process in `/proc/<pid>/comm` (`cmd:<name>`); before that its bytes show as Unknown. `/proc/<pid>/comm` is world-readable, so `CAP_SYS_PTRACE` is not needed (risk table: resolved). Unknown keeps only traffic from cgroups with no rule (the root cgroup, kernel threads, more than 65535 apps).
- **Rule shape.** Chain `out` (output hook, priority 300) jumps to 16 level chains holding `socket cgroupv2 level N <id> ct mark set <app id> counter accept`; chain `in` (input, priority -150) jumps to `in-apps`, one `ct mark` rule per app, then counts Unknown. The app id is the mark's top 16 bits, so a mark set by others survives in the low 16. Every verdict is `accept`. The skeleton is installed atomically; apps and scopes follow in batches of 48 netlink messages, because one batch for 200+ scopes overflowed the netlink socket's receive buffer (ENOBUFS) in the namespace test.
- **Forwarded traffic** (containers and VMs routed out of the metered interface) is one `docker:forwarded` bucket; containers' own sockets are still counted per container (`docker:<id12>`), and Hearth renames them `docker:<name>` through its Docker module, so a recreated container keeps its usage.
- **Bytes are layer 3**: nftables counts IP packets, the interface also counts link-layer headers, so Hissa's sums run slightly below vnStat's (the namespace test checks within 5%).
- **Live counters go through Hearth's WebSocket hub** (topic `hissa`, one message per minute flush and per network change) instead of a separate `/api/hissa/live` endpoint; reads of the API never reach netd, so they add no audit lines.
- **Engine interface** is `Install`, `AddApp`, `AddScope`, `RemoveScope`, `Counters`, `Present`, `Teardown`: Phase 2 has no profile to `Apply`.
- **Data model:** tables are `STRICT`; `hissa_networks` gains `name`, kind `other` and `last_seen_at`, and gets `profile_id` with `hissa_profiles` in Phase 4; `hissa_session_apps` (new) keeps each session's per-app totals so a flush seen twice adds only its difference.
- **One new Go dependency:** `github.com/google/nftables` v0.3.0 (with `mdlayher/netlink` and `mdlayher/socket`), so no `nft` process is started (SECURITY S7).

Adjustments found in Phase 4 (2026-12-21)

- **Verdict chains.** A scope's rule marks the connection and jumps to its app's chain `v-a<id>`, whose one rule counts and accepts or counts and drops. Changing a verdict rewrites that chain in one atomic batch, so counters and open sessions survive. Unknown and forwarded traffic have chains of their own.
- **Fail-open is the kernel's job:** the table carries the nftables owner flag and goes with netd's netlink socket, even on SIGKILL. `nft delete table inet hissa` is therefore refused while netd runs; the ways out are pause, or stopping `hearth-netd`. A fail-closed table has no owner and can be deleted by hand.
- **Blocked bytes** are counted apart (`blocked` in `ListApps` and `CountersFlush`) and are never usage.
- **Essentials** are matched by whole cgroup path (`system.slice/...`), so a user unit with a system service's name gains nothing. DHCP and ICMP without a cgroup have rules of their own.
- **netd keeps the profiles** per network in `control.json`, so rules apply before hearthd runs. `hearth.db` is the source: hearthd sends the profile when a network becomes current and on every change. The pause survives restarts and ends only on resume.
- **hearthd sends whole profiles** (`SetProfile`); `SetRule` exists for other callers.
- **Containers:** bridged containers are allowed or blocked together as `docker:forwarded`. Rules for one container apply to its own sockets (host networking) and are translated from name to id.
- **Terminals** get the Unknown verdict until their first packet names them, then their command's. A tab keeps the name of its first networking command.
- **Screens:** the Hissa page has an Access choice per app (it edits the current network's profile), a profile per network, and a Profiles card. Starting to use a profile that blocks, making a profile in use block by default, deleting one, pausing and resuming are confirmed first. Allowing or blocking one app is not: the same control undoes it.
- **Beside ufw and Docker:** `test/helpers/coexist.sh` runs a real ufw and a private Docker daemon in namespaces: containers and host are blocked apart, both rule sets stay unchanged, and ufw's own deny wins over Hissa's allow.
- **Phase 2 bug fixed:** metering started by `SetNetworkPolicy` stopped following new apps when the call ended.

Adjustments found in Phase 5 (2026-12-21)

- **Caps** are per app and per network, in MB of 1,000,000 bytes, both ways together. A reached cap blocks the app until the session, the day (local time) or the billing cycle ends. netd checks them at every counter poll (5 s), so an app can pass its cap by what it moves in one poll.
- **A network's data plan** (`cycle_cap_mb`, `cycle_start_day`) only warns, at 80% and when used up. It counts this computer only. It also sets when billing cycles start, and stays with the network when its profile changes.
- **Throttle both ways.** The spec's `limit rate over` rule is in the app's send chain and in a receive chain of its own. Incoming bytes over the rate were already sent over the metered link once, so they are counted and then dropped; TCP slows down. The kernel's bucket holds one second of the rate and 64 KB, so a quiet app starts with a short burst.
- **netd keeps its own usage ledger** (`usage.json`, `usage-days.json`): caps hold before hearthd runs and after a reboot.
- **Two new events:** `CapEvent` and `AppBlocked` (an app without a rule was stopped by the profile's default). hearthd stores each once (`hissa_events.ident`), notifies through `internal/alerts`, and finds caps reached while it was not running from the next flush. Blocked apps are told together, 20 s after the first.
- **Unknown-app prompt:** the Hissa page asks "Allow once", "Allow always" or "Keep blocked". Once is `SetRule` with `once`, held in `state.json` for the session; the endpoint is `POST /api/v1/hissa/once`.
- **Forecast** is arithmetic in the page: the mean of the last five minutes against what is left of each cap.
- **Units:** the Hissa page shows decimal units (MB), as data plans are sold. The rest of Hearth keeps binary units.
- **Data model:** `hissa_rules.rate_kbps` holds kilobytes per second, as in the nftables rule. `hissa_events` gains `ident`; the last 2000 events are kept.
- **Bundle:** the Hissa and Tabib pages are loaded on their first visit.
- **Tests:** `iperf3` is not used; the namespace test measures both directions with its own TCP peer, so CI needs no extra package.

Adjustments found in Phase 6 (2026-12-21)

- **Who runs what.** `hearth-fixd` runs `sleep`, `brightness_keys`, `touchpad_use` and `camera_frame`, which need root. `brightness_set`, `microphone` and `fingerprint_touch` need none, so hearthd runs them as the user: logind's `SetBrightness`, `pw-record`, and `fprintd` over the system bus.
- **`RunProbe` keeps one argument.** There is no `step`: one call is one probe, and the page says what to do before it starts.
- **Two probes end with a question** (`needs_user`): did the brightness change, and is this the camera's picture. The answer makes them `pass` or `fail`, and the evidence says that the user decided.
- **The picture** comes back as a JPEG inside the reply (at most 48,000 characters of base64), stays in hearthd's memory and is gone once the question is answered.
- **Sleep** uses a `CLOCK_BOOTTIME_ALARM` timer of 30 s and logind's `SuspendWithFlags`, so a program that inhibits sleep is respected. The time asleep is boot time less monotonic time.
- **`hearth-fixd.service`** has `CAP_WAKE_ALARM` and, instead of `PrivateDevices`, a device list with input (read) and cameras. `ProtectClock` is off because it takes `CAP_WAKE_ALARM` away; `@clock` calls are filtered instead, and `/dev/rtc` cannot be opened. systemd reads the device list when the unit starts, so a camera whose driver loads later is found only after the helper has been idle and started again.
- **VM tests** (`test/vm`): an Ubuntu 24.04 or Debian 13 system (`build.sh DIR noble|trixie`) with systemd, NetworkManager, polkit and GRUB in QEMU, with a virtual camera, keys and touchpad and a real suspend. Brightness and the fingerprint reader have no virtual device and are tested against a fake bus; the microphone was tested against a real PipeWire with a test tone.
- **Data model:** `tabib_guided` (migration 0030) keeps the last 20 tries of each guided probe.

Adjustments found in Phase 7 (2026-12-22)

- **Recipes are JSON,** which YAML 1.2 contains, so no parser is added. `recipes/README.md` has the format. Shipped ones are in the helper's binary; an administrator's own go in `/etc/hearth/tabib/recipes`.
- **No `CreateRestorePoint` command.** `ApplyRecipe` always makes one first, so it cannot be forgotten. `VerifyFix` is new: it runs the recipe's probe and stores the result with the fix.
- **`ApplyRecipe` takes the hash of the plan** from `DryRunRecipe`, so what is applied is what the user saw.
- **One table, `tabib_fixes`** (migration 0031), not three. Recipes come from the helper on each call, and restore points must be usable without Hearth, so the helper's files are the truth and the table is a copy for the history.
- **Fixed units do the work outside the sandbox:** `hearth-fix-{initramfs,hwdb,udev,sysfs,apt}.service`. `hearth-fixd` itself gets write access to the drop-in folders only.
- **The two udev units keep the host's network namespace.** With `PrivateNetwork` the kernel's device events never arrive and `udevadm trigger --settle` waits until it times out. They can open netlink and local sockets only. The VM test found this.
- **`audio_config` needs WirePlumber 0.5.** Older releases (Debian 12, Ubuntu 24.04) read Lua files, and 0.4 has a file named `wireplumber.conf` as well, so the check looks into it. The step is refused there with the reason.
- **After an undo** the initramfs and the hardware database are built again, so they are equal in content, not byte for byte: an initramfs has time stamps. The test compares every other path by hash.
- **Shipped recipes:** firmware packages a probe can name, processor microcode, the fingerprint service and the Synaptics touchpad option. Recipes for the owner's laptop need its model (open question).
- **Purging Hearth** with fixes in place keeps `/var/lib/hearth/tabib`, so they can still be undone after installing it again; the package says so when it is removed.
- **Tests:** `test/vm/tests/fixes.sh` applies and undoes each step type and compares files, packages and settings; `fixes-safety.sh` kills the helper half way, undoes from a terminal with Hearth stopped, and purges the package.

Adjustments found in Phase 8 (2026-12-22)

- **A profile decides.** Updates are held only on a network whose profile says so (`defer_updates`, on in the shipped "Hotspot strict" and "Travel"). A metered network without a profile only counts, as before.
- **Two sources are told, the rest are blocked.** hearth-netd stops the two apt timers and sets snapd's `refresh.metered`. PackageKit, Flatpak's system helper, Docker and apt's own services get block rules, so a download that starts anyway fails instead of using data. A rule in the profile or "allow once" wins.
- **What was changed is remembered** in `hold.json`, written before the change: a timer the user had turned off stays off, and a `refresh.metered` the user had set comes back. A clean stop of hearth-netd releases everything; after a kill, the next start goes on from the file.
- **Between networks nothing is released.** Losing the hotspot is not the same as having an unmetered network.
- **No `snap refresh` is forced.** snapd catches up by itself once `refresh.metered` is back.
- **Docker downloads asked for in Hearth** wait in a list and run on release exactly as approved, also after a restart of hearthd; each has "Download now" and "Do not download". Installing an app pulls as well, but carries its whole definition, so it is refused with the reason instead of queued. `docker pull` in a terminal fails while held.
- **Flatpak** apps are updated on release only if the user turns that on.
- **Sayl** is paused and resumed over the session bus (`org.sayl.Queue` `Pause` and `Resume`), also when it starts later. `SetRateLimit` and `ListActive` are not used yet.
- **Data model:** `hissa_deferred` and `hissa_options` (migration 0032).
- **Tests:** `test/vm/tests/deferral.sh` runs hearth-netd in its real sandbox with the real NetworkManager, systemd and snapd, and hearthd as the user, and also covers what Phases 2 and 5 could only test with fakes: a cap that cuts a download and the notification for it.
- **Bundle size:** the translation strings are packed at build time, which made room for this page.

Adjustments found in Phase 9 (2026-12-22)

- **`GRUB_DEFAULT=saved` is not needed.** Debian's and Ubuntu's `/etc/grub.d/00_header` obey `next_entry`, which `grub-reboot` sets, with every `GRUB_DEFAULT`, and forget it before the entry starts. So nothing is asked and `/etc/default/grub` is not touched. The generated menu is checked for that code; without it the fix is refused.
- **GRUB must be able to write.** On LVM, RAID, encryption, Btrfs or ZFS, GRUB cannot forget the choice and would start the trial again each time. There the fix is refused with the reason. ext4 and FAT are accepted.
- **The trial entry** is a copy of the running kernel's own entry with the parameter and `panic=30`, so a kernel that stops starts the machine again by itself. After `update-grub` the usual entry is compared with what it was; any difference undoes the fix.
- **A trial that did not come up** (the kernel's command line lacks the parameter after a restart) is taken back by the next call to hearth-fixd, and hearthd makes one 40 s after its start. So is a trial that was started and not checked before the next restart.
- **Kept only when it works.** During a trial, any failure the check reports keeps it from being kept, not only the original finding: a sleep that fails in another way is no improvement.
- **One file per recipe**, `/etc/default/grub.d/hearth-tabib-<id>.cfg`, not one shared `hearth-tabib.cfg`, so each fix is undone alone.
- **systemd-boot:** the trial is a new entry file and `bootctl set-oneshot`. The kept parameter is added by `/etc/kernel/install.d/95-hearth-tabib-<id>.install` whenever `kernel-install` writes an entry; the running kernel's entry is written again at once. It needs `/etc/kernel/cmdline`, because without that file `kernel-install` copies the options of the running trial. A unified kernel image is refused.
- **Fixed units:** `hearth-fix-{grub,grub-once,grub-clear,sdboot,sdboot-once}.service`.
- **Polkit is in** (`org.hearth.tabib.boot`, password each time): hearth-fixd asks before a boot-level `ApplyRecipe` and before `StartKernelOnce`. Undoing asks nothing.
- **Kernel regression watch** is in hearthd: 4 minutes after the first start of a kernel it has not seen, the automatic probes run once and are compared with the last run on another kernel. Battery and firmware updates are left out. New problems give one notification and a card on the Tabib page, with "Start the previous kernel once" (new command `StartKernelOnce`) and "Dismiss". The default kernel is never changed.
- **Two recipes:** `backlight-native` (`acpi_backlight=native`) and `sleep-deep` (`mem_sleep_default=deep`, only where the firmware offers it).
- **Tests:** `test/vm/tests/boot.sh` runs over several real starts, once with GRUB and once with UEFI and systemd-boot: a parameter that takes the disk away, a good one that is kept, an older kernel started once, and the undo from a terminal.
- **On Debian 13 (2026-12-22):** `boot.sh` (GRUB and systemd-boot), `deferral.sh`, `fixes.sh`, `fixes-safety.sh` and `guided.sh` pass in a Debian 13 VM, and `make itest` passes all 791 checks in its Debian 13 container.

Adjustments found in Phase 10 (2026-12-25)

- **Recognising a hotspot is hearthd's work, not netd's.** The device kind and the gateway's MAC are in `NetworkChanged` already, and hearthd reads the gateway's address itself, so neither the root helper nor its protocol changed. The hints: a phone on a cable or over Bluetooth; Wi-Fi in 172.20.10.0/28; Wi-Fi whose gateway has a phone maker's MAC (systemd's `20-OUI.hwdb`) or a locally administered one, because Android makes one up for each hotspot. Google, Xiaomi and Huawei Technologies are left out: they sell routers under the same names.
- **Asked once** means `hissa_networks.hotspot` (migration 0044) holds the reason and then the answer, and never goes back to empty. There is one notification, and a card on the Hissa page until it is answered. Nobody is asked about a network whose metering they have already chosen. Yes sets the policy to always, with the profile chosen in the card; no changes nothing. An answer that could not be carried out leaves the question.
- **A mode's profile stands in for every network's own** (`hissa_profile` under `[session]` in the mode's file) and does not change them. The networks that were sent it are remembered, so each gets its own back when the mode ends, also one joined meanwhile. Holding updates is the profile's own switch, and pausing containers was already a mode item, so one switch does all three. A mode is blocked, and says so, while `hearth-netd` cannot be reached.
- **The test for modes runs in the integration container**, not the VM: Debian's NetworkManager and `hearth-netd` in its sandbox, with a veth as the phone (`test/itest/hissa.sh`). Wi-Fi is not in it, so the hotspot question is covered by unit tests only.
- **History** is one card for both ideas: a network's days and its top apps, one billing cycle at a time, up to 24 back. `CycleStart` moved to `internal/helper/proto`, so hearthd and netd count from the same day.
- **Count and control without metering** (added 2026-12-26 at the owner's request). Policy `watch` makes Hissa active on a network that is not metered: `Network.active` says where Hissa works, `metered` keeps meaning that data is scarce. The table, counts, profile, limits and caps are the same; updates are not held, `connection.metered` goes back to `unknown`, and a mode's profile does not reach such a network. It is stored in `hissa_networks.watched` (migration 0045), because widening the CHECK on `metered_policy` would mean dropping a table that the usage refers to.
- **No eBPF backend.** Phase 2 measured 200 scopes at about 20 ms of CPU a minute; there is nothing to gain.

Adjustments found in Phase 3 (2026-12-21)

- **Layout.** `internal/helper/sysroot` is the root-path abstraction (on Go's `os.Root`, so a link cannot leave a captured tree); probes, fingerprint and capture are in `internal/helper/fixd`; the Hearth side is `internal/tabib`; the CLI is `cmd/hearth-tabib` with `capture` only until Phase 7. Fixture trees live in `internal/helper/fixd/testdata/sysroots/<model>/`.
- **Nothing is written, so brightness is not tried.** Section 5.7 has the automatic brightness probe write a value and read it back. Phase 3 is read-only, so the probe lists the interfaces and flags competing ones; the write moves to the guided step in Phase 6. Its finding says that changing it was not tried.
- **Eight automatic probes:** `brightness`, `camera`, `touchpad`, `fingerprint`, `wireless`, `battery` (with temperatures), `drivers` (missing firmware files, devices without a driver, CPU microcode; section 3.1) and `firmware` (fwupd). The machine fingerprint is `GetMachine`.
- **Evidence is typed:** findings (a stable code, a level, a subject and a likely Debian package), items with facts, and matching kernel log lines. The UI translates the codes. The status follows from the findings: any failure is `fail`, any warning `partial`. A probe that could not read the kernel log says so and is never a clean pass. Hardware missing from a laptop is `fail`, from a desktop `skipped` (SMBIOS chassis type). A probe the helper could not run is stored as `skipped` with the finding `probe_not_run`.
- **Services** are asked over the system bus (UPower, fwupd, fprintd); in a captured tree their answers are files under `hearth/`. Without UPower the battery comes from sysfs. The kernel log is `journalctl -k -b -o cat` through `internal/safeexec` with wholly fixed arguments.
- **libfprint's supported list** is read from the udev hwdb file systemd ships, which libfprint generates, so it follows the installed release and needs no copy in Hearth.
- **The machine hash** is an HMAC of the model fields and CPU under a random salt in `/var/lib/hearth/tabib/salt` (root 0600). No serial number or machine-id is read. Two identical laptops have different hashes, and a purge of the package makes a new one.
- **`hearth-fixd.service`** drops `ProcSubset=pid` (the probes read `/proc/cpuinfo` and the kernel release), may write `/var/lib/hearth/tabib`, and has `CPUQuota=50%`. It still has no capability, no device access and no network.
- **Capture is a closed list of files**, each cut down to what the probes use; the kernel log keeps only hardware lines with addresses, serial numbers, the hostname and the user's name removed. A test captures every fixture tree again and requires the same answers, so a probe cannot read a file that capture does not save.
- **The four trees in the repo are made up** (`example-*`). A tree of the owner's laptop comes from `sudo hearth-tabib capture`.
- **API:** `GET /api/v1/tabib/machine`, `POST /api/v1/tabib/runs` (202; the probes follow in the background, one run at a time), `GET /api/v1/tabib/runs/{id}`, and `GET /api/v1/tabib/runs` (new: the last 20, for the history list). Progress goes to the WebSocket topic `tabib`. The last 50 runs are kept.
- **Data model:** tables are `STRICT`; `tabib_machines` gains `fingerprint` (the whole result as JSON), so the Machine card works while the helper is away.
- **No new dependency.**

Open questions for Mohammed

- What are Hearth's backend stack and database, so the module glue can match it? (Phase 0 can answer this from the repo.)
- Which laptop model do you use, so Phase 7 starts with real recipes for it? (`sudo hearth-tabib capture` answers this and gives CI a real fixture tree.)
- Does Sayl already have a local control API, or does Phase 8 add one?
- How is Hearth installed today (script, `.deb`, Docker)? The helpers must run on the host, not in a container.
- Is the modes switcher built yet?
- Answered in Phase 9: boot-risk fixes ask for the password through Polkit.

## 12. Competitor notes

From product knowledge and earlier research, not re-checked on 2026-12-10. Prices are not in the source.

| Competitor | What it does (feature to take) | Price | Gap we exploit | Source |
|---|---|---|---|---|
| TripMode (macOS) | Allow-list per network; usage per app per session, day and month; block at a data limit | not in source | macOS only; Hissa brings it to Linux inside Hearth | product knowledge |
| GlassWire (Windows) | Usage timeline; alert when an app uses the network for the first time; data plan tracking per network | not in source | Windows only | product knowledge |
| NetLimiter (Windows) | Per-app speed limits and quotas | not in source | Windows only | product knowledge |
| Little Snitch (macOS), OpenSnitch, Portmaster (Linux) | Interactive allow or deny prompts; rule profiles | not in source | Hissa adds metered-network profiles, caps and deferral in one place | product knowledge |
| picosnitch (Linux) | Per-process bandwidth accounting; reliable executable identification | not in source | Accounting only; Hissa adds enforcement and deferral | product knowledge |
| Android Data Saver, Windows metered connection | Background data restriction and update deferral on metered networks | not in source | No Linux desktop equivalent across apt, Snap, Flatpak, Docker and Sayl | product knowledge |
| vnStat | Cheap persistent interface totals | not in source | Interface only, no per-app; used as Hissa's cross-check | product knowledge |
| hw-probe and linux-hardware.org | Hardware probe format, anonymised upload, per-device status database | not in source | Diagnosis data, no fixes with undo | product knowledge |
| Canonical Checkbox | Structured test plans for suspend, camera, audio and input with guided manual steps | not in source | Testing, not fixing | product knowledge |
| fwupd and LVFS | Firmware update check; signed metadata | not in source | Firmware only; model for Tabib's signed index | product knowledge |
| Arch Wiki laptop pages | Knowledge behind most recipes | free | Manual steps; Tabib makes them reversible recipes with verify probes | product knowledge |
| ubuntu-drivers, Linux Mint Driver Manager | Detect missing firmware and driver packages | not in source | Drivers only, no per-model fixes | product knowledge |
| Windows troubleshooters | "Did this fix it?" after each fix, with undo | not in source | Windows only | product knowledge |

## 13. CLAUDE.md

Merge this block into Hearth's existing CLAUDE.md as a new section. Keep Hearth's own commands and conventions; this section only adds rules for the two modules and the helpers.

```markdown
## Hissa and Tabib modules (spec: docs/specs/hissa-tabib.md)

Hissa: metered-network mode (per-app counting, allow/throttle/block, caps,
deferral). Tabib: laptop hardware diagnosis and reversible fixes. Both talk
to root helpers over typed Unix-socket commands. The Hearth backend never
runs as root.

### Stack
- Root helpers and TTY CLI: Go 1.24+ in helpers/ (google/nftables,
  godbus/dbus/v5, coreos/go-systemd/v22). One static binary each.
- Hearth modules: Hearth's existing backend and UI stack and database. Do not
  add a second stack.
- Protocol: JSON lines, v1 envelope, schemas generated into
  helpers/proto/schema/ and committed.
- Check the latest stable version of each dependency before pinning.

### Commands
- Helpers build: cd helpers && go build -o ../bin/ ./cmd/...
- Helpers test: cd helpers && go test ./...
- Helpers lint: cd helpers && golangci-lint run
- Schema generation: cd helpers && go generate ./internal/proto/...   (CI
  fails if schemas drift)
- Namespace tests (root): cd helpers && sudo -E go test -tags netns
  ./tests/netns/...
- Dev call: sudo ./bin/hearth-helperctl netd Ping
- Hearth backend and UI: use Hearth's existing commands.

### Directory map
- helpers/cmd: hearth-netd, hearth-fixd, hearth-tabib (TTY CLI),
  hearth-helperctl (dev).
- helpers/internal/proto, server, audit, sysroot: shared helper code.
- helpers/internal/netd: metered, scopes, engine (nft), counters, defer.
- helpers/internal/fixd: probes, restore, recipes, steps, boot.
- helpers/testdata: golden nft rulesets, captured sysroots. helpers/tests:
  netns and VM tests.
- packaging/: systemd units, sysusers.d, tmpfiles.d, logrotate, nfpm.
- modules/hissa, modules/tabib: Hearth-side code (follow Hearth's module
  layout).
- recipes/: local Tabib recipes (same schema as the future community repo).

### Rules for helpers
- Only typed commands from the dispatch whitelist. Never accept a shell
  string, a raw nft or bash snippet, or a path outside a per-step whitelist.
- Reject unknown commands and unknown fields. Max 64 KiB per line.
- Audit every privileged action to /var/log/hearth/audit.log before
  returning.
- hearth-netd: only CAP_NET_ADMIN and CAP_BPF. Event-driven; no polling while
  unmetered. Touch only table inet hissa; never flush or edit other tables.
- hearth-fixd: socket-activated, exit after 60 s idle. Never resident.
- Probes take a root path argument (sysroot) so they run on fixtures in CI.
- Tabib writes only hearth-tabib-prefixed drop-ins, atomically (temp file,
  fsync, rename). Write the restore manifest before the first change.
- Boot-level steps go through the trial boot (grub-reboot or bootctl
  set-oneshot) and are promoted only after a passing verify probe.
- package_install: official Debian packages only; remove only what Tabib
  installed.

### Rules for the Hearth side
- The UI binds to 127.0.0.1 only. Check Host and Origin on every request.
  CSRF on every state-changing request. Confirm dialog and rate limit for
  destructive or boot-level actions.
- Validate every helper reply against the generated schema.
- Charts are inline SVG sparklines. No chart library.

### Resource budget (release blocker)
- hearth-netd unmetered: under 15 MB RSS, 0% CPU. Metered: under 20 MB, under
  0.5% CPU, one disk flush per minute.
- hearth-fixd idle: not running.

### Do not
- Do not run the Hearth backend as root or give it sudo.
- Do not edit existing system files in place.
- Do not add per-site browser filtering.
- Do not test boot-level fixes on the dev machine; use the VM tests.
- Do not add time estimates or emoji to docs.

### Workflow
- Work phase by phase from docs/specs/hissa-tabib.md. Tick the checklist
  items there as you finish them.
- Phase 0 fills the Hearth integration map (section 5.2) before any glue
  code.
- Stop at the end of each phase and summarise what was built, what was
  tested, and any open questions.
```

## 14. First prompt for Claude Code (Phase 1)

```
You are working in the existing Hearth repo. Read docs/specs/hissa-tabib.md
and CLAUDE.md fully before writing code. If the "Hissa and Tabib modules"
section is not yet in CLAUDE.md, merge it from section 13 of the spec first.

Build Phase 0 and Phase 1 only. Do not start Hissa metering (Phase 2) or
Tabib probes (Phase 3).

Phase 0 deliverables:
- Read Hearth's code and fill every "Found in repo" cell in section 5.2 of
  the spec (write "not present" where something does not exist). If an
  assumption is wrong, record the adjustment in section 11 "Assumptions" and
  adapt only glue; keep the module boundaries and the helper protocol.
- helpers/ Go module (Go 1.24+), gofmt, golangci-lint; CI jobs for vet, lint,
  go test, plus a sudo job slot. Use Hearth's existing CI if it has one.
- packaging/ skeleton: systemd units, sysusers.d, tmpfiles.d, logrotate,
  nfpm.yaml. Do not install anything on my machine.
- Check the latest stable version of each dependency before pinning.

Phase 1 deliverables (S0 shared helper foundation):
- helpers/internal/proto (v1 envelope, Ping types, error codes, 64 KiB line
  limit, unknown fields rejected, schema generator into helpers/proto/schema/),
  internal/server (Unix socket, SO_PEERCRED, deadlines, whitelist dispatch),
  internal/audit (append-only JSON lines with fsync).
- hearth-netd serving Ping on /run/hearth/netd.sock (root:hearth 0660), idle
  with no polling.
- hearth-fixd serving Ping via systemd socket activation on
  /run/hearth/fixd.sock, exiting after 60 s idle.
- hearth-helperctl dev CLI.
- systemd units (netd with only CAP_NET_ADMIN and CAP_BPF plus the sandboxing
  in section 5.9; fixd socket with SocketGroup=hearth, SocketMode=0660),
  sysusers.d group hearth, tmpfiles.d, logrotate, nfpm config that adds
  Hearth's service user to group hearth.
- Hearth-side helper client in Hearth's own language that validates replies
  against the generated schemas.
- GET /api/helpers/status and GET /api/audit (adapt paths to Hearth's
  router), and a small Helpers panel in Hearth's settings.
- Web UI hardening: add any of the four controls in section 5.4 that Phase 0
  found missing, and tests for all four.

Acceptance criteria:
- Helpers panel shows ok for both helpers; every Ping is in
  /var/log/hearth/audit.log with peer uid and pid.
- hearth-fixd is not running before the first call and exits about 60 s after
  the last connection.
- A user outside group hearth gets permission denied on both sockets.
- Unknown command, unknown field and oversize line are rejected with typed
  errors and audited.
- Requests with Origin http://evil.example, Host evil.example, or a missing
  CSRF token are refused; Hearth is not reachable on the LAN address.
- hearth-netd idle RSS under 15 MB and 0% CPU over 60 s.

Tests required:
- Go unit tests: codec cases, dispatch whitelist, audit writer, schema drift
  check.
- Go integration tests: socket server with a client and permission checks;
  fixd idle exit using systemd-socket-activate in the sudo job.
- Hearth backend tests for Host, Origin, CSRF and loopback bind.
- A resource check script for hearth-netd.

Tick the Phase 0 and Phase 1 checklists in docs/specs/hissa-tabib.md as you
go. When Phase 1 is done, stop and summarise: the filled integration map,
what was built, test results, any assumption that turned out wrong, and the
exact commands I should run to install the units and try it on my machine.
```

## Sources

The original plan ("Hearth: Hissa and Tabib feature plan", 2026-12-10) cites no web links. Competitor features in section 12 come from product knowledge and earlier research in the planning chat, and were not re-checked online when the spec was written. Assumptions about Hearth were not checked against its repo.
