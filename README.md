<div align="center">

<img src=".github/social-preview.png" alt="Hearth: a light, local system manager for Debian" width="100%">


**One local page for your Debian machine:** monitor it, manage it, free its disk and get it back when it breaks.

[![Release](https://img.shields.io/github/v/release/mohammed-w-mosabeh/Hearth?color=f59e0b)](https://github.com/mohammed-w-mosabeh/Hearth/releases/latest)
[![CI](https://github.com/mohammed-w-mosabeh/Hearth/actions/workflows/ci.yml/badge.svg)](https://github.com/mohammed-w-mosabeh/Hearth/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)
![Debian 13](https://img.shields.io/badge/Debian-13%20amd64-a81d33)

[**Download**](https://github.com/mohammed-w-mosabeh/Hearth/releases/latest) · [Screenshots](#screenshots) · [Features](#features) · [Security](#security-model) · [Install](#install)

</div>

It replaces parts of Homepage, Portainer, btop, Cockpit, a cron UI and the GUI package manager. It runs on `127.0.0.1` only, has no account and no telemetry, and speaks English and Arabic.

## Screenshots

<table>
<tr>
<td width="50%" align="center"><a href="docs/design/fusha/map.dark.ltr.jpg"><img src="docs/design/fusha/map.dark.ltr.jpg" alt="What fills the disk"></a><br><sub><b>What fills the disk</b></sub></td>
<td width="50%" align="center"><a href="docs/design/plus/launcher.dark.ltr.jpg"><img src="docs/design/plus/launcher.dark.ltr.jpg" alt="Launcher"></a><br><sub><b>Launcher</b></sub></td>
</tr>
<tr>
<td width="50%" align="center"><a href="docs/design/plus/restore.dark.ltr.jpg"><img src="docs/design/plus/restore.dark.ltr.jpg" alt="Restore points"></a><br><sub><b>Restore points</b></sub></td>
<td width="50%" align="center"><a href="docs/design/plus/backups.dark.ltr.jpg"><img src="docs/design/plus/backups.dark.ltr.jpg" alt="Backups that test themselves"></a><br><sub><b>Backups that test themselves</b></sub></td>
</tr>
<tr>
<td width="50%" align="center"><a href="docs/design/plus/updates.dark.ltr.jpg"><img src="docs/design/plus/updates.dark.ltr.jpg" alt="Updates explained"></a><br><sub><b>Updates explained</b></sub></td>
<td width="50%" align="center"><a href="docs/design/plus/permissions.dark.ltr.jpg"><img src="docs/design/plus/permissions.dark.ltr.jpg" alt="App permissions"></a><br><sub><b>App permissions</b></sub></td>
</tr>
</table>

<p align="center"><sub>All screenshots use invented data.</sub></p>

## Features
- **Monitor**: CPU, memory, disks, temperatures, fans, GPU, battery and network, live and with history, forecasts and event markers on every chart.
- **Services and apps**: systemd units, desktop applications, processes and resource caps; crashes, sleep and boot analysis; a journal viewer.
- **Docker**: containers, images, networks, volumes, Compose projects and cleanup with previews.
- **Apps**: stacks deployed from a validated spec, with secrets, danger flags, backups, restore and an optional `<app>.localhost` proxy.
- **Packages**: apt through PackageKit, Flatpak and Snap, with "restart needed"; **Uninstall completely** with orphaned dependencies, leftovers and a 7-day restore.
- **Network**: listening ports and who owns them, connections, the firewall (ufw) and connectivity checks.
- **Security**: a posture page, Lynis, integrity watch, access review and an audit log of every change.
- **Automation**: scheduled jobs, alerts, Modes (one switch for a set of changes, reversible) and Automations (when, if, then) with a dry run over the last 7 days.
- **Also**: a Home page with a health ring and tiles for your services, a terminal, Ctrl+K for everything, a local CLI, reports, and settings backup.

## If this machine broke now, what could you get back?

Hearth answers that on its first page, and does the work behind the answer.

- **Restore points**: before an update the old versions are kept, and the whole system before a large one. If a service stops working afterwards, you see its name, its log and the way back. `hearth-rescue` works when the desktop does not start.
- **Backups that test themselves**: restic to a disk, a server or a cloud. Files really are restored each week and compared, so the page says "Last proven restore", not "last backup". The recovery kit works without Hearth.
- **Config history**: every change in `/etc`, who made it, and undo.
- **Updates explained**: why an update did not arrive, and what the next one brings.

## Everything you host, one click away

- **Launcher**: type an address once. States, live numbers for 35 apps, and **Why?** when one does not open, with the fix. Imports Homepage, Dashy, Homer, Heimdall and bookmarks.
- **App permissions**: what each Flatpak app can really reach, side doors included, with switches and an exact undo.
- **Shared folders and Tailscale**: a Samba share in one minute with a test that really connects; your Tailscale network, only to look at.
- **AI clients**: let an AI program on this computer read what Hearth knows. There is no tool that changes anything, secrets are hidden and names replaced.

Guides: the Launcher ([English](docs/modules/launcher.md), [العربية](docs/modules/launcher.ar.md)), recovery ([English](docs/modules/recovery.md), [العربية](docs/modules/recovery.ar.md)), updates and permissions ([English](docs/modules/updates-and-permissions.md), [العربية](docs/modules/updates-and-permissions.ar.md)), sharing and AI ([English](docs/modules/sharing-and-ai.md), [العربية](docs/modules/sharing-and-ai.ar.md)). What could go wrong and what stops it: [threat model](docs/plus/THREATS.md).

## Fusha: free up space safely

**Disk space** (Fusha, Arabic for "room to breathe") finds what fills the disk, says what happens if each thing goes, and holds what you clean up for three days so you can take it back.

![A scan, a review, a cleanup and a restore](docs/design/fusha/cleanup.gif)

- **Knows what comes back**: build output of projects at rest, tool and browser caches, AI models, Docker, apt, the journal. Each is labelled *Rebuilds*, *Downloads again*, *Kept, then gone* or *Gone for good*.
- **Never surprises you**: nothing moves outside the plan you reviewed. What Git tracks, what is open in a program, keys, and anything that changed since the review are refused.
- **Explains the gap**: deleted files that a program still holds, reserved blocks and snapshots, so `df` adds up.
- **Light**: 400,000 files in under a second and 40 MB of memory on the build machine; nothing runs between scans.

Guide: [English](docs/modules/fusha.md), [العربية](docs/modules/fusha.ar.md). How it resists links, races and hostile files: [threat model](docs/fusha/THREATS.md).

## Security model
Hearth can change a machine, so it is built around a few fixed rules:
- **Localhost only.** `hearthd` serves the UI on `127.0.0.1`. There is no LAN listener and no remote access.
- **Not root.** `hearthd` runs as you, as a systemd user service, and refuses to run as root.
- **A broker for root work.** What needs root goes through polkit, or through `hearth-broker`, a small socket-activated service with a closed list of methods. Nothing is ever run through a shell.
- **Every change is checked.** A state-changing request needs the session token and passes `Origin` and `Host` checks, so another site in your browser cannot drive it.
- **Preview, confirm, audit.** Destructive actions show what they will do first, ask, and are written to an audit log.
- **No telemetry.** Hearth has no account and sends nothing anywhere. It reaches the network only for what you ask of it (a connectivity check or service address you saved, a package or image update, a backup to a place you chose).

The full list is in [`docs/SECURITY-INVARIANTS.md`](docs/SECURITY-INVARIANTS.md). To report a vulnerability, see [`SECURITY.md`](SECURITY.md).

## Install

Hearth targets **Debian 13 (trixie), amd64**, with systemd and polkit.

### From a release
Download `hearth_<version>_amd64.deb` and `SHA256SUMS` from the [releases page](https://github.com/mohammed-w-mosabeh/Hearth/releases) into one folder, then:

```sh
sha256sum -c SHA256SUMS
sudo apt install ./hearth_*_amd64.deb
```

**The packages are not signed yet.** `SHA256SUMS` only shows that the download matches what was published. If that is not enough for you, build from source.

### From source
You need Go 1.27.5, Node.js 22 with npm, `make`, `git` and `desktop-file-utils`.

```sh
git clone https://github.com/mohammed-w-mosabeh/Hearth.git
cd Hearth
make tools     # pinned build tools into .tools/bin, nothing system-wide
make deb       # dist/hearth_<version>_amd64.deb
sudo apt install ./dist/hearth_*_amd64.deb
```

### After installing
Open **Hearth** from the application menu, or run `hearthd open`. The service starts with your session (`systemctl --user status hearthd`). The local CLI is `hearth`: `hearth status`, `hearth ports`, `hearth alerts`.

To use the Docker pages and anything else that goes through the broker, your user must be in the `hearth` group; the installer and the UI say so:

```sh
sudo usermod -aG hearth "$USER"   # then log out and back in
```

To remove Hearth and what it wrote for the system: `sudo apt purge hearth`. Two things are kept on purpose, and the purge says so: app backups and uninstall archives under `/var/lib/hearth`, when there are any, and your own settings and history in `~/.local/share/hearth` and `~/.config/hearth`.

## Known limitations
- One machine, one user session, Debian 13 on amd64. Other distributions and architectures are not tested.
- English and Arabic only.
- Packages are unsigned, and there is no apt repository yet.
- No remote or LAN access, by design.
- Docker is managed through the broker; rootless Docker and Podman are not supported.
- The terminal and several pages need a desktop session (D-Bus user bus, polkit agent).

## Develop
Go, and Svelte 5 + Vite + TypeScript for the UI, which is embedded in the binary.

| Command | What it does |
|---|---|
| `make tools` | install the pinned build and lint tools into `.tools/bin` |
| `make dev` | hearthd with the Vite dev server, still on 127.0.0.1 |
| `make build` | the web bundle and the binaries |
| `make check` | lint, tests and vulnerability scan |
| `make itest-docker` | disk space on a real Docker, in a throwaway container |
| `make itest` | integration and browser tests in a Debian 13 container with systemd and Docker |
| `make bench` | the resource budget |
| `make deb` | the `.deb` |

Start with [`CONTRIBUTING.md`](CONTRIBUTING.md). The design is in [`docs/SPEC.md`](docs/SPEC.md), [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md), [`docs/SECURITY-INVARIANTS.md`](docs/SECURITY-INVARIANTS.md) and [`docs/ROADMAP.md`](docs/ROADMAP.md); the interface in [`docs/design/ember.md`](docs/design/ember.md).

Written and maintained by **Mohammed Mosabeh** ([@mohammed-w-mosabeh](https://github.com/mohammed-w-mosabeh)).

## License
Apache-2.0, Copyright (c) 2026 Mohammed Mosabeh. See [`LICENSE`](LICENSE), [`NOTICE`](NOTICE) and [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md).
