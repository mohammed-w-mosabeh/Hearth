# Changelog

Every release of Hearth, newest first. Versions follow the git tags. The detail of each change is in [`docs/ROADMAP.md`](docs/ROADMAP.md), phase by phase.

## Unreleased
- Disk space: **Scan the whole disk** works when `/home`, or a disk under it, is a partition of its own. It failed with "Could not do that."
- Disks and Disk space are one item in the sidebar, with a tab for each. Old links and shortcuts still work.
- Terminal: programs that use 24-bit colours show them, instead of the plain text colour.
- Hissa: **Count and control** on any network, Wi-Fi or cable, without calling it metered: what each app uses, speed limits, caps and blocking work, updates are not held and other programs are not told to save data. **Control apps here** gives the network a profile in one click.
- Hissa: a history of each network, per day and by app, one billing cycle at a time.
- Hissa: a network that looks like a phone's hotspot is noticed the first time, and Hearth asks once whether it is one.
- Modes: a mode can set the Hissa profile used on metered networks, so that one switch also limits apps and holds updates. Reverting gives each network its own profile back.

## 1.11.0 — 2026-12-25
Eight features: restore points, backups that test themselves, config history, updates explained, app permissions, shared folders and Tailscale, AI clients, and the Launcher.

- **Launcher**: the Home tiles became a page of their own. Type an address once and Hearth fills in the rest; hosts with several addresses, services that open at the first one that answers, search with typos forgiven, digits, `/go/<name>` and `hearth open <name>`. "Why can't I open it?" names the one cause and its fix. Old tiles are kept. Arrange it with the mouse or the keyboard into groups and pages, choose sizes, colours, a background and small cards, find icons, and take it along as one page or as bookmarks. Live numbers for 35 apps, containers and anything else that answers with JSON; services found on this machine or on one address; import from Homepage, Dashy, Homer, Heimdall and a browser.
- **Config history** (group Recovery): every change in `/etc` with who made it, differences between any two dates or from the package's own file, your changes to the system, files that wait for a decision after an update, a search for when a line appeared, and an undo that shows the result, has it checked and can itself be undone. Files with secrets are listed without their content.
- **Updates**: why each package is not at its newest version, one reason with its evidence and the way out; which package source is in trouble and in which line; what every update brings, from its changelog; a repair for an interrupted package change; and an update dialog that downloads first and asks for the password once.
- **Restore points**: before an update Hearth saves the versions it replaces, also for apt in a terminal if you agree. Afterwards it looks at what stopped working, names it with its log, and offers the way back to the exact old versions.
- **Full restore points**: the whole system without your files, as a Btrfs snapshot or as a copy on another disk, before large updates and when you ask. The first look says what it will be, where, and what it leaves out. `hearth-rescue` goes back from a terminal, from recovery mode or from the boot menu when nothing else starts, and finishes a restore that was cut off. A card to print has the steps for this machine.
- **Backups** of your files with restic: to another disk, a disk you plug in, SFTP, S3, Backblaze B2, a restic server or an rclone cloud. One page to set up, a recovery kit that works without Hearth, a red warning when both copies would be on one disk, and no old run is deleted after something odd happened to your files. They are proven, not assumed: every week a real restore, and an urgent message when something is damaged. Browse, search and restore old versions. A second backup holds what only root can read, such as the archives of your apps.
- **App permissions**: what every Flatpak app can really reach, in plain words and with the side doors: "Well contained", "Can read all your files" or "Not really sandboxed". Turn it around to see who can reach the camera, your files or your SSH keys. Switches without a password, each change undone to the exact file, and a notice when an update gives an app new rights.
- **Shared folders**: share a folder of yours with Samba, one step at a time, with the address for each kind of device, a QR code and a test that really connects. Guests never get in, and folders with keys in them are refused. Also shows who is connected, open files, old protocols and what the firewall lets in.
- **Tailscale**: your private network at a glance, only to look at: devices, direct or through a relay, when the sign-in ends, warnings, and what is published. Anything open to the whole internet is red in Security and on Home.
- **AI clients**: let an AI program on this computer read what Hearth knows, to explain why something is slow or what changed. It can only read, is off until you switch it on, and gets no secrets; names and addresses are placeholders. A token and limits for each client, the text to paste for ten programs, every call in a list, and one click to pause all.
- **Everywhere**: Home answers "If this machine broke now, what could you get back?" and counts failed backup tests and services that are down. Automations can make a restore point, run and test backups and check a service, and start when a service goes down or comes back; they can never roll back or restore. `hearth restore`, `backups`, `config`, `updates`, `permissions`, `shares`, `tailscale`, `launcher` and `ai` in a terminal, with `--json`. The weekly report has all of it in one table.
- The Launcher says when a tile's container has a newer image, and **Why?** says whether other services on the same machine answer. Restore points say when the printed rescue card is out of date, and Changes leads from an update to the point made before it.
- Going back to a full restore point follows no folder that was swapped for a link meanwhile.
- A backup disk that lost power in the middle of a run no longer keeps the next run from storing.
- Guides in English and Arabic for all of it.
- Fixed: `Ctrl K` pressed again at once no longer closes itself.
- **Services**: a reload action.
- hearthd needs about 9 MB less memory when idle.

## 1.10.0 — 2026-12-23
Three modules, and root helpers of their own for two of them.

- **Fusha, "Disk space"**: a map of the disk, what fills it by name, and a cleanup that is reviewed first. Finds build output of projects at rest in over 20 ecosystems, tool and browser caches, AI models, old installers, Docker, apt, the journal, core dumps, Flatpak, Snap and the Trash. What goes is held for 3 days and can be put back. Ghost space, growth, two actions for automations, a Home row and `hearth space`. Takes over from the Space advisor.
- **Hissa**: metered networks. Counts per app, limits or blocks an app, caps, and holds back downloads until the network is free again.
- **Tabib**: finds hardware trouble on a laptop and offers fixes that can be undone, from the page or from a text console.
- Terminal: shells start again under the packaged sandbox on a real host, and closing a tab ends an idle shell.
- Settings: grouped by topic without holes between the cards. Scrolling no longer leaves an empty screen, on Settings or on long lists such as Services.

## 1.9.0 — 2026-11-14
- First public release under Apache-2.0: licence and third-party notices, security policy, contributing guide, reproducible release build with `SHA256SUMS`.
- `hearthd` turns transparent huge pages off for itself, which keeps idle memory under the 40 MB budget.

## 1.8.0 — 2026-11-11
Automations, and the two phases before it, which were merged without a release of their own.

- **Automations** (Phase 12): one rules engine, "when a trigger fires, if conditions hold, then run steps". 21 trigger kinds, approvals for privileged and destructive steps, protected targets, cooldowns and a global limit that pauses everything, a dry run over the last 7 days, Test now, a gallery of templates. Alert rules and mode triggers became automations.
- **Uninstall completely** (Phase 11, planned as 1.7): removes a program with its newly orphaned dependencies, running parts and leftovers, for apt, Flatpak, Snap, AppImage and manual installs, with a preview and a restore within 7 days.
- **Modes** (Phase 10, planned as 1.6): a named set of changes switched on and off together, with a snapshot to revert to, triggers, approvals and unattended grants. Replaces Profiles.

## 1.5.0 — 2026-11-08
- **Apps**: stacks deployed from a validated spec only, with a canonical compose file, path checks, secrets, danger flags behind a separate polkit action, an import of existing Compose projects with a dry run, backups, scheduled backups and restore, and an optional `<app>.localhost` reverse proxy on 127.0.0.1.

## 1.4.0 — 2026-11-04
- **Ember redesign**: new tokens and typography, a grouped rail, the pulse strip, a Home page with a health ring and a Needs attention queue, an inspector drawer beside every list, motion and empty states, WCAG AA checks. The old UI was removed.

## 1.3.0 — 2026-11-02
- **Security and automation**: Lynis audits, a firewall (ufw) page, integrity watch, access review, a local API with the `hearth` CLI, and Compose updates.

## 1.2.0 — 2026-11-01
- **Insight**: forecasts, event markers on every chart, crashes and OOM kills, sleep and power history, connectivity checks, a log explorer, a hardware inventory and Homepage checks.
- Also the work planned as 1.1: unit editing and resource caps, SMART, more alerts, Docker networks and volumes, "restart needed", unattended-upgrades status, a backup of Hearth's own settings and the Arabic locale.

## 1.0.0 — 2026-10-31
- First complete version: live monitoring with history, applications, services, processes, Docker through the root broker, Homepage tiles, packages, network and ports, a terminal, scheduled jobs, alerts, games, settings, reports, the security posture page, a change timeline, the space advisor and boot analysis.
