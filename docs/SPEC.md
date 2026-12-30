# Hearth — Product Spec

Single-machine (this Debian laptop) manager + monitor. Everything is auto-discovered on install; nothing has to be added by hand except the Launcher's services (entered through a form, with auto-suggestions).

Priority: **P1** = v0.x MVP, **P2** = v1.0, **P3** = after v1.0. Tags like **(P2, v1.2)** mark features planned for that release (`docs/plan/phases-6-8.md`).

## Shared concepts
- **Item**: anything discovered (app, tool, package, container, image, game, service, port...). Has a stable ID (`<kind>:<source>:<native-id>`), so user overrides (rename, description, hide, favorite, tags) survive rescans.
- **Action**: typed operation on an item with a `risk` level:
  - `safe` (start app, view logs) → no confirm
  - `reversible` (stop container, stop service) → no dialog, toast with Undo for 5 s
  - `destructive` (remove package, delete image, kill -9) → preview + confirm dialog (type the name for high-impact)
  - `privileged` → additionally requires polkit authentication
- **Audit log**: every action recorded (time, origin: local, action, target, result).

## Modules

### 1. Home & Quick Views (P1)
- Draggable card grid: CPU, RAM/swap, each disk, GPU, temperatures, battery, network throughput, latest alerts, the Launcher's services.
- Cards are hideable/reorderable; layout saved per user.
- **Health ring** (P2, v1.4): 0–100 from documented deductions (failed units, firing alerts by severity, pending security updates, exposed listeners, disk forecast < 7 days, restart needed, SMART warnings, hardening index drop); clicking it lists exactly which apply, no hidden weighting.
- **Needs attention** (P2, v1.4): a queue from the same sources, one row per item with its primary action through the existing actions, previews and confirmations; snooze for 24 h.

### 2. Applications (P1)
- Sources: `.desktop` files (`/usr/share/applications`, `~/.local/share/applications`, Flatpak exports, `/var/lib/snapd/desktop/applications`), AppImages in `~/Applications`, `~/Downloads`, `~/.local/bin`.
- Grid with icons, search, filter by source/category, favorites.
- Actions: launch (as a transient user service `app-hearth-<id>@<n>.service`, started by the systemd user manager over D-Bus, so usage is measurable and stoppable as a group and the app does not inherit hearthd's sandbox), close, uninstall (via owning package manager), open containing folder.

### 3. Tools (P2)
- Every executable in `$PATH` (plus the usual user and manager bin directories) with: owning package (dpkg's file lists, or the Flatpak/Snap/pip/npm/cargo/Go listing; cached), version (the owner's version, or a Go binary's build info), short description (`whatis`/`apropos`).
- Listed programs are never run to learn about them (SECURITY S7): no `--version`.
- Actions: open in terminal, open man page, remove owning package.

### 4. Packages (P1)
- Managers: apt/dpkg, Flatpak, Snap, pip (user), npm -g, cargo, go bin.
- Columns: name, version, size, source repo, manual/auto, held, update available (security flagged).
- Actions: install, remove, purge, update, update all, hold/unhold, show files/deps/reverse-deps.
- Removal always simulated first; show the full list of what will be removed. Packages with `Priority: required` or `Essential: yes` cannot be removed from the UI.

### 5. Docker (P1)
- **Containers**: state, health, uptime, CPU/RAM/net/blkio with history, ports, mounts, networks, env (secrets masked), labels, restart policy. Actions: start, stop, restart, pause, remove (confirm), logs (live), exec shell (xterm), inspect JSON.
- **Images (detailed)**: repo:tag, ID, digest, size (unique vs shared), created, architecture/OS, default user, exposed ports, entrypoint/cmd, env, labels, full layer history with the command per layer, containers using it, "update available" (compare local digest with registry, on demand), optional Trivy vuln scan if installed. Actions: remove (blocked if in use unless forced with confirm), tag, pull latest.
- **Networks and volumes**: driver, project, used by, volume size; remove an orphan after a preview (the name is typed for a volume).
- **Compose projects**: grouped by `com.docker.compose.project` label; start/stop/restart whole project; show compose file path.
- **Compose update** (P2, v1.3): for an existing project, pull and recreate after the image update check; the config is rendered first and anything with an S12 risk refused; the preview shows which services change image digest.
- From v1.5, Compose projects move to Apps (section 22); projects Hearth does not manage stay there, in a Detected group, with these actions.
- **Networks & volumes**: list, size, used-by, remove orphans.
- **Cleanup**: dangling images, stopped containers, orphan volumes, build cache — show reclaimable size before acting.

### 6. Launcher (P1; replaces the Homepage tiles)
- Opens anything you host, on this machine or another. A **service** has a name, one or more addresses, a short name, an icon, a group, tags, a digit, an optional parent (the app it helps) and an optional container. A **host** has one or more addresses; changing them moves every service on it.
- **Add**: type an address, with or without a scheme and port. Hearth asks it once, then fills in the name, the icon and the host. Nothing is saved without the user saving the form. **Find services** offers, with the reason, containers with published ports (named by their `homepage.*`, `homarr.*`, `glance.*` or `hearth.*` labels) and local HTTP listeners; what answers on about 60 common ports of one typed home address; and what a Homepage, Dashy, Homer, Heimdall or bookmarks file holds. Only what is ticked is added. A new container is one quiet line on the page until it is answered.
- **Open**: a tile is a plain link to the first address that answers. Also from the search box (typos forgiven, Enter opens), the digits 1 to 9, `Ctrl K`, Home, `/go/<short name>` and `hearth open <short name>`.
- **States**, each with a shape and a word: up, up and asks for login, slow, certificate problem, down, container stopped, this machine offline, paused, not checked. Checks run once a minute while a page shows them; in the background only for services with an alert, down after two failures in a row.
- **Why can't I open it?** goes through network, name, host, container, port, firewall, certificate and the app's own answer, stops at the first cause and offers its fix.
- **Arrange** (an Edit mode): groups, groups inside groups one level deep, and pages as tabs; drag and drop, and the same from the keyboard with the Move button of each tile; undo, redo, and Cancel, because nothing is saved before Done. A colour per group, collapsed groups, favourites (the row on Home), and hidden services that only the search finds.
- **Look**: tiles as cards, compact or icon only, for all or for one; columns; sorted by hand, name, most used or recently opened, with counts that stay in Hearth's database and can be cleared; a background picture that Hearth encodes anew and dims until text on it reaches 4.5:1; small cards for a clock, a note and the weather, all off by default. Demo view swaps names, addresses and numbers for a screenshot.
- **Icons**: the app's own, the built-in set, an upload, a letter, or a search in Dashboard Icons. hearthd fetches and keeps them; the browser never does.
- **Live numbers**: up to four per service, once a minute while the page shows them. Built in for the apps in [`CARDS.md`](plus/CARDS.md), for containers from Docker's own numbers, and for any other app through a custom card: a path, headers, and fields picked by clicking in the real answer, with formats and limits. A card that fails keeps its last numbers, their age and the reason. Keys stay in hearthd and go only to the address they were saved for.
- **Take it with you**: a page that opens without Hearth, a bookmarks file, or Hearth's settings file. What is named like a key in a link stays out.
- Web search is off until an engine is chosen in Settings. Nothing typed leaves the machine before that.
- Left out on purpose: other sites in a frame, users and single sign-on, Kubernetes, Swarm and remote Docker, news, stock and video cards, other people's scripts, stored passwords.

### 7. Games (P2)
- Steam (`libraryfolders.vdf`, `appmanifest_*.acf`), Lutris (`pga.db`), Heroic (JSON stores), `.desktop` with `Categories=Game`.
- Show cover, size on disk, last played, playtime (tracked by Hearth when launched through it). Launch Steam via `steam://rungameid/<id>`.

### 8. Resources & per-app usage (P1)
- CPU (total + per core, freq), load, RAM, swap, disk I/O, GPU (util, VRAM, temp, power, processes — NVML for NVIDIA, sysfs for AMD/Intel), temperatures (all hwmon/thermal sensors with labels), fans.
- **Processes grouped by application** (by cgroup/systemd scope or desktop app, fallback by executable): CPU, RAM, disk R/W, network, GPU, estimated power.
- Actions: terminate (SIGTERM), kill (SIGKILL, confirm), freeze/resume (SIGSTOP/SIGCONT), renice/ionice, set memory/CPU cap via cgroup.
- History retention: 1 s resolution in-memory for 10 min; 1 min for 7 days; 1 h for 1 year (SQLite, downsampled).
- **Event markers** (P2, v1.2): boots, package upgrades, alerts, profile switches and container restarts on every chart, from the change timeline.
- **Crashes and OOM** (P2, v1.2): app crashes from systemd-coredump journal entries and kernel OOM kills from the journal, linked to the app, unit or container, with counts over time. Read-only.

### 9. Disks & battery (P1)
- Disks: usage per mount, I/O speed, SMART (temp, reallocated sectors, power-on hours, SSD life %, short/long self-test and its result) via broker, folder size explorer.
- Battery (UPower): %, state, health (full vs design capacity), cycles, discharge rate W, time remaining, 7-day chart, power profile switch (power-profiles-daemon).
- **Forecasts** (P2, v1.2): "disk full in N days" per mount from the 1 h history (linear fit over 7 and 30 days, shown only when the fit is meaningful); battery wear trend (full vs design capacity over time).
- **Sleep and power** (P2, v1.2): current logind inhibitors, suspend/resume history from the journal, battery charge threshold (50–100) where the kernel exposes `charge_control_end_threshold`.

### 10. Services (P1)
- All systemd units (system + user): state, sub-state, enabled, memory/CPU from cgroup, description.
- Actions: start, stop, restart, enable, disable, mask/unmask, view journal, edit via drop-in override (never edit the original unit).
- Critical units (`dbus`, `systemd-*`, `NetworkManager`, `polkit`, `hearth*`, display manager) require double confirmation with a clear warning.

### 11. Network & ports (P1)
- Listening sockets: proto, address (highlight `0.0.0.0`/`::` as exposed), port, process, user, service, container.
  Other users' sockets name their service or container (from the socket's cgroup) and that unit's main process; the exact process only for the user's own sockets.
- Active connections, per-interface and per-app throughput, IPs, DNS, gateway, Wi-Fi SSID/signal, VPN state, firewall status (nftables/ufw).
- Actions: stop owning process/service/container, open in browser if HTTP.
- **Lineage view ("What is this?")**: port → process → systemd unit → package → container.
- **Connectivity** (P2, v1.2): periodic checks of gateway, DNS resolution and user-chosen targets (TCP connect, or unprivileged ICMP where `ping_group_range` allows), latency charts, outage log. Data usage per interface per day and month, optional monthly cap for metered connections.
- **Firewall rules** (P2, v1.3): when ufw is active, list rules and allow/deny/delete a port rule (proto, port, optional source CIDR) with preview; enabling allowed, disabling needs typed confirmation. nftables rule sets stay read-only.

### 12. Settings (P2)
- Only via D-Bus: NetworkManager (Wi-Fi, connections), brightness, power profile, audio (PipeWire via `wpctl`), date/time zone (timedated), hostname (hostnamed), autostart apps, reboot/shutdown/suspend (logind).

### 13. Terminal (P1)
- xterm.js + PTY over WebSocket, multiple tabs, runs as the user. "Open terminal here" for folders, containers (`docker exec`), tools.

### 14. Scheduler (P2)
- Form: name, command or script, schedule (visual builder → systemd `OnCalendar`, or `OnBootSec`, `OnUnitActiveSec`), run as user or root (root requires polkit), timeout, notify on failure.
- Implemented as real systemd `.service` + `.timer` units (user units in `~/.config/systemd/user`, root units via broker in `/etc/systemd/system`, prefixed `hearth-job-`). `Persistent=true`.
- Run history from journal: start, duration, exit code, output. "Run now", pause, delete.

### 15. Alerts (P1)
- Rule = metric + condition + duration + severity (+ quiet hours). Hysteresis to avoid flapping. One notification per incident until resolved.
- Defaults: disk > 90%, RAM > 90% for 5 min, CPU > 95% for 3 min, CPU/GPU temp > 90°C for 1 min, battery < 15% discharging, SMART failing, container exited unexpectedly, unit failed, scheduled job failed, new listener on 0.0.0.0.
- Also: container unhealthy, out-of-memory kill in a container, log line matching a pattern (RE2).
- Channels: desktop notification (`org.freedesktop.Notifications`), optional ntfy URL, optional SMTP.
- More rules (P2, v1.2): disk forecast full within 7 days, internet down/back, monthly data cap, new USB device. (P2, v1.3): hardening index drop, integrity watch change.

### 16. Reports (P2)
- Machine report (period): resource summary, top consumers, alerts, change timeline, disk/battery health, security posture.
- Item report: one app/container/service usage over time, peaks, restarts/crashes.
- Export: self-contained HTML, Markdown, PDF (browser print). Scheduled weekly report.

### 18. Unique features (P2 unless noted)
- **Command palette** Ctrl+K: search every item and action (P1).
- **Security posture**: exposed listeners, firewall state, SSH config (root login, password auth), pending security updates, `debsecan` CVEs, privileged containers, world-writable files in PATH.
- **Change timeline**: packages installed/removed, units changed, containers created/deleted, new listeners; diff two snapshots.
- **Profiles**: named sets of containers/services/apps to start/stop together ("Dev", "Gaming" — auto-stop heavy stuff when a game launches and restore after, "Battery"). Become Modes in v1.6 (section 23).
- **Fusha** (replaced the Space advisor; `docs/specs/fusha.md`): disk map, stale project artifacts, tool, AI, system and Docker caches; every item says how it comes back; preview, 3-day hold, restore.
- **"Why is my fan loud?"**: one-click explanation from top consumers + temps.
- **Per-app energy estimate**.
- **Sandbox run** (P3): run an unknown script/tool in a throwaway container with no network and a read-only bind of one folder.
- **Boot analysis**: `systemd-analyze blame` / critical-chain.
- **Journal viewer** with filters (unit, priority, time, text).
- **Log explorer** (P2, v1.2): containers and units, RE2 search, level colouring, split view of 2–4 sources, repeated lines grouped with a count. Bounded memory, no persistent log copy.
- **Lynis** (P2, v1.3): only if installed, on request or a schedule the user sets; warnings and suggestions linked to the affected Hearth page where one exists; hardening index over time.
- **Integrity watch** (P2, v1.3): baseline hashes of sensitive files the user owns (`~/.ssh/authorized_keys`, `~/.ssh/config`, shell rc files, `~/.config/autostart`, `~/.config/systemd/user`, `~/.local/bin`) and a read-only list of `/etc/sudoers.d` and `/etc/cron.*` names; alert on change, diff for text files the user can read, accept as new baseline.
- **Access** (P2, v1.3): SSH login successes and failures from the journal (by source and day), active logind sessions, read-only users & groups view flagging members of `sudo` and `docker` (docker group = root).

### 19. Hardware (P2, v1.2)
- Inventory from sysfs and DMI: CPU, memory, board/BIOS, PCI and USB devices, disks.
- Firmware devices and available updates via fwupd's D-Bus API; applying an update goes through fwupd's own polkit.

### 20. Local API and CLI (P2, v1.3)
- `hearth` CLI (`status`, `ports`, `alerts`, `units`, `containers`, `--json`) talking to hearthd on 127.0.0.1 with a separate read-only token.
- Tokens page: create and revoke read-only tokens. Optional OpenMetrics `/metrics` on the same listener, read-only token required.

### 21. Ember interface (P2, v1.4)
- Visual and navigation redesign only (`docs/design/ember.md`): warm dark-first tokens, status as colour plus shape, IBM Plex Sans, IBM Plex Sans Arabic and JetBrains Mono.
- Grouped collapsible rail: Overview, Workloads, System, Automation, Insight & security. Every existing route URL keeps working.
- Pulse strip on every page; inspector drawer for every list, linkable with `?inspect=<item id>`; inline sparklines; WCAG AA contrast and axe-checked accessibility in LTR and RTL.
- Also designs the Apps and Modes screens, with fixtures only, and reserves their Home rows and health-ring deductions.

### 22. Apps (P2, v1.5)
- Each app is a Compose stack managed by Hearth, on `#/stacks`, separate from desktop Applications on `#/apps`. Stored root-owned: a validated spec, a generated compose file and `secrets.env`.
- Lifecycle: deploy, start, stop, restart, update with a digest preview, remove (volumes kept unless a separate typed confirmation says otherwise), logs, health, restart policy.
- Images only: `build` and `env_file` are refused. Bind mounts only under roots approved per stack. Ports default to 127.0.0.1; anything else is a per-stack opt-in shown as exposure.
- Danger flags: S12 risks refused by default, some allowed by per-stack, per-flag opt-in with a warning, a password each time and an audit entry; `privileged`, `/` and `/etc` binds and unconfined `security_opt` are never allowed.
- Import: a dry-run shows the converted spec, what would be refused and why, and the changes needed. Running services and data are never touched without a per-stack confirmation; volumes and binds are reused in place, and no data is copied.
- Backups: on request or on a schedule, optionally stopping the stack, to `/var/lib/hearth/backups/<stack>/<timestamp>.tar.zst`, keeping the last N. Restore previews what is overwritten, then needs a typed confirmation.
- Secrets: masked, revealed by a click and a password.
- Optional reverse proxy for `<app>.localhost`, loopback by default, LAN a separate opt-in. Never proxies Hearth.
- Compose projects Hearth does not manage stay listed as Detected, with their existing actions.

### 23. Modes (P2, v1.6)
- Modes extend Profiles; existing profiles migrate and keep restore-on-revert.
- Definitions are TOML files in `~/.config/hearth/modes/`, validated on load and reloaded on change. An invalid file is ignored with a visible error. Stacks are referenced by name only.
- Session actions: wallpaper, Do Not Disturb, brightness, power profile, the Hissa profile on metered networks, opening apps, NetworkManager connections and VPN. GNOME first, with other desktops detected. Apps are never closed.
- Manual switch: one password prompt covers all of a mode's stack actions.
- Automatic triggers (schedule, Wi-Fi connection, battery level, display connect/disconnect) apply session actions directly. A stack action needing authorization becomes a notification to approve, never an unattended prompt. A per-stack grant may allow unattended stops. A trigger arms only by a click in Hearth.
- Revert restores exactly what the mode changed, from a snapshot of session settings and running stacks.

### 24. Config history (P2, v1.11)
- Every change in `/etc`: when, what, and who made it (a package, Hearth, by hand with the user who became root, or unknown). Taken every hour, around package changes and before Hearth writes there; etckeeper's commits stand in the same timeline.
- Per file: the change line by line or side by side, any two dates, and the package's own version.
- **Your changes to this system**: settings files that differ from their packages, and files no package owns. **Waiting merges**: keep mine or take the package's.
- "When did this line appear?" searches the whole history.
- **Undo** one file or everything one cause changed, with the exact result shown first, a check by the program that reads the file, and then the offer to reload the service. An undo can be undone.
- Files that hold secrets are listed without their content, and lines that may hold one are masked and say so. Rules: SECURITY S29.

### 25. Updates explained (P2, v1.11)
- For each package that is not at the newest version its sources know, **one main reason** in plain words with its evidence and what to do: held, pinned, needs packages added or removed, blocked by another package, released in steps, newer only in backports or in a source that is off, no source at all, or updated but still running the old version.
- For the system: sources in trouble (file, line and apt's own words), old lists, no security source, more than one Debian release, automatic updates that are off, skip a source or failed, an interrupted dpkg with a repair, and downloads that Hissa holds back.
- For each waiting update: versions, source, size, change on disk, security, services it restarts, reboot, major version jumps, and **What's new**: only the changelog entries newer than the installed version, with CVE numbers, and NEWS.Debian on request.
- **The update dialog** fetches the lists, shows what will change, downloads, and then installs. The password is asked for once.
- Rules: SECURITY S30.

### 26. Restore points (P2, v1.11)
- **A light point** before each update from Hearth, after a yes also before updates from outside it (apt in a terminal, automatic updates), and whenever asked for. It holds the exact version of every package, the package files of all versions about to be replaced or removed, a config history snapshot, the kernels, and which services ran and listened.
- A version that could not be saved is named before the update starts.
- **After every update** Hearth looks at what ran before: failed units, services that no longer run or listen, name resolution, half-installed packages and the login screen. What stopped working is named on Home and on the page with the last lines of its log and a way back. Nothing goes back by itself.
- **Roll back**: the preview lists what goes back, what is removed because the update added it, and what stays and why. Core packages, kernels and boot loaders stay; databases stay unless chosen. Then the settings files the update changed are offered one by one.
- Keeps 20 by default (3 to 100). A point can be pinned; the newest one after which everything worked is always kept.
- **A full point** (off until set up) holds the whole system except the user's files, containers' data and databases: a snapshot by snapper on Btrfs, otherwise Hearth's own copy on the Linux disk with the most room that is not the system's. The check before the first one says which way and why, where, how large, how much stays free, what is in and what is not, each bind mount with a choice, and every risk. Not possible on ZFS, with systemd-boot or without a fitting disk; it says so, and light points work on.
- Full points are made before large or deep updates (once a day at most) and on request. 5 are kept by default (1 to 20).
- **Going back** to one lists packages, settings and folders, asks for `RESTORE` and the password, makes a light point first, and then offers the restart. A restore that was cut off comes first on Home and on the page and can be finished.
- **`hearth-rescue`** does all this without Hearth, network or desktop: from a terminal, from recovery mode, or from its entry in the boot menu when the system no longer starts. It goes back to full and light points, undoes a change in `/etc` and starts the kernel from before.
- **The rescue card**, to print: how to reach it on this very machine.
- Rules: SECURITY S31 and S32.

### 27. Backups (P2, v1.11)
- **One page to set up**, with defaults that fit: home with the size of each folder, every day, 7 daily, 4 weekly and 12 monthly runs. Caches, the Trash, virtual machines' disks and what can be built or downloaded again are left out, with how much that saves; a git repository's own files are always stored.
- **Where to**: a folder on another disk, a disk of its own known by its UUID (also NTFS), SFTP, S3-compatible storage, Backblaze B2, a restic REST server or a remote of rclone. A place inside the files is refused, and the same physical disk needs a yes to a red warning.
- **When**: every day, when the disk is plugged in, or by hand. Waits below 30% battery and, for servers and clouds, on a metered network; makes up for a missed run.
- **The recovery kit**: where the backup is, its password and the plain commands that restore it without Hearth, as a file and to print. The first run waits until part of the password was typed back. A kit that lies only inside what is backed up is named.
- **Runs** show what was new, changed and gone, what could not be read, and why one failed in plain words. After a run with far more changes than usual old runs stay until the user has looked.
- **"Last proven restore"** is the headline, not the last run. Every week the structure is checked, a slice of the data is read and a handful of files is really restored and compared; a full rehearsal on request says how long it took. A failed test is urgent and says which file, from which run and what to do. One that did not run is never shown as passed.
- **Going back**: browse a run, search in all of them, see a file's versions, look at text and pictures, and restore to a new folder. In place needs the typed word, and what is replaced goes to the Trash first.
- **The system's own backup**: what the user cannot read (archives of apps, config history, the package lists of restore points) goes to a disk, S3 or a REST server under a password and a kit of its own, with the same schedule and tests. Restoring puts archives of apps back where the app's own restore finds them, which is offered right there.
- On Home when a backup failed, is overdue, did not pass a test or found something odd.
- Rules: SECURITY S33.

### 28. App permissions (P2, v1.11)
- **What each Flatpak app can reach**, in plain words, for apps of the user, of everybody and of further installations: files, camera and microphone, network, devices, other apps, system. Each right says where it comes from: the app itself, an override of the administrator, one of the user (for all apps or for this one), or an answer in a dialog.
- **One honest line per app**: well contained; contained, with exceptions; can read all your files; not really sandboxed. The rules behind it are on the page.
- **Who can reach what**: pick the camera, microphone, files, SSH keys, location, network or other windows and see every app that can and how, also through a side door: all devices include the camera, the sound connection includes the microphone, X11 shows other windows and keys, and an app that can leave the sandbox reaches everything.
- **Switches** for the user only, without a password: overrides for Flatpak's rights, the permission store for answers from dialogs. Each says what is likely to stop working. A change that opens a way out of the sandbox is asked about. The app is restarted only when the user says so.
- **Changes** are saved first, listed, and undone to the exact file; "Back to the app's defaults" as well. What Flatseal or the user wrote is shown and kept.
- **An update that adds a right** raises a notification and an item on Home with the difference.
- Rights this version does not know are shown as text. Programs that are not Flatpaks are listed once, with the fact that nothing here limits them.
- Rules: SECURITY S34.

### 29. Shared folders and Tailscale (P2, v1.11)
- **Shared folders** (`#/shares`): whether Samba is installed and runs; every share from `smb.conf` and every user share, who may read or write, guests; who is connected and which files are open; SMB1, the networks it listens on and what the firewall lets in; and what is wrong, such as a folder that is gone.
- **Making a share**: one step at a time until it is possible (install, join the group `sambashare`, log in again, set a Samba password), then a folder, a name and who may change files. Guests never get in. The whole home, hidden folders, folders of the system and folders that hold keys are refused, with the file that is the reason.
- **After that**: the address for Windows, macOS, Linux and Android, a QR code, a test that connects with the password and then checks that nobody gets in without one, and a tile in the Launcher. Letting the local network through the firewall is a question of its own.
- Shares in `smb.conf` are shown, never changed; their history is in Config history.
- **Tailscale** (`#/tailscale`), to look at only: connected or why not, name and addresses, each device with online or last seen and direct or through a relay, exit node, networks behind a device, when the sign-in ends with an alert 7 days before, Tailscale's own warnings, its version and a waiting update, and what serve and funnel publish. `netcheck` on request. Every change is a command to copy.
- Funnel, which opens something to the whole internet, is critical in Security and on Home.
- Names of other people's devices are hidden until asked for. An address of a device can be added to a host in the Launcher.
- Rules: SECURITY S35.

### 30. AI clients (P2, v1.11)
A server for the Model Context Protocol, so that an AI program on this computer can explain what Hearth sees. It only reads. Off until switched on; "Pause all" is one click.
- **Two ways in.** `hearth mcp --client ID` is a command that the AI program starts itself; it passes messages to hearthd on loopback. Or `POST /mcp` (Streamable HTTP) on hearthd's own listener with a token. No new port, no network. The current protocol version and four older ones.
- **Each client** has a name, a token, the groups of tools it may use, a privacy level, days until it runs out, when it was last used, and Revoke. The page (`#/ai`) says in one sentence whether what it reads stays on this computer or goes to a company.
- **Tools**: system, processes, hardware, disks, starts, crashes, services, containers, network, firewall, updates, security, changes, restore points, backups, alerts and the Launcher, each a summary in plain words and as structured data; logs are a group of their own, off at first. Three ready questions: why is it slow, what changed, is it healthy.
- **Privacy**: secrets are always masked. People, computers, Wi-Fi names, mail and public addresses come as placeholders that stay the same, unless the client runs a model on this computer and the user allows more.
- **Watched**: every call is in the audit log and in a list on the page. What was sent can be opened for one hour.
- **Connecting**: the exact text and its place for Claude Code, Claude Desktop, Codex, Gemini CLI, Cursor, VS Code, LM Studio, Open WebUI, ollmcp (Ollama) and any other program, with "Test connection". Hearth writes in no other program's files. The page says which were tried with the real program.
- Rules: SECURITY S36.

### 31. The eight areas together (v1.11)
- **Home**: one headline answers "If this machine broke now, what could you get back?" with the last point of the system, the last restore of files that was proven, and the settings that changed since. It is also on top of Restore points, Backups and Config history. Needs attention and the health ring have a row for each trouble (weights in `docs/design/ember.md`).
- **Automations**: "make a restore point", "back up now", "test a backup" (of files and of the system) and "check a Launcher service" as steps that need nobody; "a Launcher service goes down or comes back" as a trigger, with a dry run on the incidents that were. Going back, undoing and restoring are never steps.
- **`Ctrl K`**: a line for each thing to do, which opens its page.
- **`hearth`**: `restore`, `backups`, `config`, `updates`, `permissions`, `shares`, `tailscale`, `launcher` and `ai` print what the pages know, or with `--json` the same as data.
- **Weekly report**: one table with the state of each area and what happened in it.
- **Small things that join them**: a Launcher tile says when its container has a newer image and leads to Applications; "Why?" says how many other services on the same machine answer; Restore points say when the rescue card was printed before the machine's layout changed; an update in Changes leads to the point made before it.
