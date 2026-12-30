# Map: what exists, and what is missing

Made in R0 (2026-12-23) from the code at 968ab41. The features are those of [`docs/specs/plus.md`](../specs/plus.md), section C.

## The eight features

| Feature | What exists already | Where | What is missing |
|---|---|---|---|
| C1 Config history | A watch over files the user owns and over the names in root's schedule and sudo folders, with a diff and "accept"; package events from dpkg's log; Hearth's own actions in the audit log | `internal/integrity`, `internal/changes/dpkglog.go`, `internal/changes` | The store in root's hands, content of `/etc`, causes, compare, search, undo. Integrity stays: it watches home, config history watches `/etc` |
| C2 Updates explained | The list of updates with holds, security updates, restart needed, unattended-upgrades state, apt's simulation and its reader | `internal/pkgs/hold.go` (`Updates`), `internal/pkgs/packagekit.go`, `internal/posture/{restart,unattended}.go`, `safeexec.AptSimulate`, `uninstall.ParseSim` | Every reason and its evidence, changelogs, the summary, the order of the update dialog, `updates.repair` |
| C3 Restore points | Nothing for the system. The pattern for jobs that outlive hearthd (oneshot units, manifests, restore) and for a rescue command on a console | `internal/uninstall/archive`, `internal/helper/fixd/fix`, `cmd/hearth-tabib` | All of it: light and full points, the apt hook, the health check, `hearth-rescue`, the rescue card |
| C4 Backups | Copies of Hearth's own database, settings export, app stack archives with a schedule | `internal/backup`, `internal/broker/stackbackup.go` | restic runs, targets, retention, tests of restores, browsing, the recovery kit, the system repository |
| C5 Flatpak permissions | Flatpak apps are discovered, updated and uninstalled | `internal/discovery/extra.go`, `internal/pkgs/{extra,userrun}.go`, `internal/uninstall/managers.go` | Metadata, overrides, the portal's permission store, the rules, the switches |
| C6 Samba, Tailscale | Listeners, interfaces and VPNs on the Network page; the firewall through the broker. No code knows Samba or Tailscale | `internal/netinfo`, `internal/firewall`, `web/src/routes/Network.svelte` | All of it |
| C7 MCP | A read-only command line and tokens limited to a closed list of GET routes | `cmd/hearth`, `internal/api/tokens.go` (`ReadOnlyRoutes`), `internal/auth` | The server, both transports, per-client entries, privacy, the call log, the page |
| C8 Launcher | Home tiles: form, groups, uploaded and built-in icons, order, URL and TCP checks while the page is open, certificate expiry, suggestions from local listeners and containers, settings export and import | `internal/homepage` (`API`, `Checker`), `store.Tile`, table `homepage_tiles` (migrations 0005 and 0018), `HomeTiles.svelte`, `TileForm.svelte` | Hosts, more than one address, the page, search, reasons, `/go/`, labels, imports, cards, arranging |

`internal/launcher` already exists and is something else: it opens Hearth's login link. The new code extends `internal/homepage` instead (P-003).

## Names in the reuse list

| The spec's word | In the code |
|---|---|
| Broker and polkit actions | `internal/broker` (`Method`, `read(...)`, `change(...)`), client `broker.Client`, actions in `packaging/polkit/org.hearth.policy` |
| Preview tokens, typed confirmation, action registry | `internal/actions`: `Registry.Handle`, `issue`, `redeem`, `Risk`; page side `ConfirmDialog.svelte` |
| Audit log | table `audit_log`; the broker's `/var/lib/hearth/audit.jsonl` |
| Change timeline | `internal/changes` (`Tracker`), `Changes.svelte` |
| Alerts and channels | `internal/alerts` (`Engine`, `Channels`: desktop, ntfy, mail) |
| Automations | `internal/automations`, spec and validator in `internal/automations/spec`; unattended runs through `Registry.RunUnattended` |
| Scheduler | `internal/scheduler`, `internal/scheduler/schedapi` (systemd timers) |
| PackageKit | `internal/pkgs/packagekit.go` |
| Holds | broker method `pkg.hold`, `internal/pkgs/hold.go` |
| Uninstall and restore | `internal/uninstall`, `internal/uninstall/{rules,archive}` |
| Stack backup | broker methods `stack.backup*`, `stack.restore*` |
| User-file integrity watch | `internal/integrity` |
| Read-only CLI and tokens | `cmd/hearth`, `internal/api/tokens.go` |
| Metered network | `internal/hissa`, `internal/helper/netd` |
| Cache catalog | `internal/fusha/catalog` |
| Trial boot and recovery on a console | `internal/helper/fixd/fix/boot.go`, `cmd/hearth-tabib` |
| Container, port and app inventory | `internal/discovery` (`DockerWatcher`), `internal/netinfo`, `internal/stacks` |
| Local names of apps | `internal/proxy` (`<app>.localhost`, S-rules of ROADMAP 9.13) |
| Connectivity | `internal/connectivity` |
| Settings export and import | `internal/backup/settings.go` |
| Masking (S19) | `internal/secret` (`Name`, `Value`, `Env`, `Line`) |
| Jobs that run on after hearthd stops | transient units through `internal/dbusx`; root's own oneshot units in `packaging/systemd` |

## Baselines

Measured on the build machine: 4 virtual CPUs, 16 GB of memory, no KVM.

| What | Now | Limit | Left |
|---|---|---|---|
| First page load, gzipped | 300,707 bytes | 307,200 | 6,493 |
| Arabic strings, a file of their own | 37,663 bytes | counted apart | |
| hearthd, idle | 36.7 MB peak, 36.1 MB average, 0.07% CPU | 40 MB, 1% | about 3 MB |
| hearth-netd, idle | 9.7 MB | 15 MB | |
| Go tests, fuzz targets | 1,292 and 132 | | |
| Page tests | 355 | | |
| Checks in the container test | 881 | | |
| Next migration | 0037 | | |
| Next security rule | S27 | | |
| GitHub Actions | Did not start: the run of 968ab41 was refused before any job began | | |

## Consequences for the plan

- **No page loads on its own today.** All 28 are in one file; only the terminal and the charts are fetched later. R2 therefore starts with a lazy route, its strings with it, before the first new page (P-004).
- **Memory.** What is not in use must not be loaded: indexes, card definitions and SDKs are created on the first request and dropped when idle.

## Reference machines

| Machine | State |
|---|---|
| L1 | Built by `test/vm/layouts.sh DIR l1` in about 30 seconds and started in QEMU without KVM; `test/vm/tests/l1.sh` checks the layout (8 checks, all passed). A start, the checks and the shutdown take about 50 seconds |
| L2, L3 | Built in R8. The kernel here can mount Btrfs |
| L4 | Built in R8. `build.sh` already makes a UEFI machine for Tabib |

One of five starts of L1 passed its checks and then did not switch off within 140 seconds. The next four did, and the console showed no cause. If it comes back in R7 or R8 it has to be explained there, because those tests cut and restart machines.
