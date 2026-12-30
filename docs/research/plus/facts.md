# Facts checked for the eight features

Checked 2026-12-23. "Read" means the primary source itself was opened. "Search" means only a search engine's extract of the official page was available, because the build machine's network does not allow that site; those are checked again when their feature is built.

| Fact in the plan | Result | Source |
|---|---|---|
| Timeshift: rsync on Linux file systems, Btrfs only with `@` and `@home` | True | Read: [README](https://github.com/linuxmint/timeshift/blob/master/README.md) |
| Timeshift leaves home out, needs hooks for a separate /boot | True. Hooks: `/etc/timeshift/backup-hooks.d`, `/etc/timeshift/restore-hooks.d` | Read: the same |
| Timeshift and Docker | True: "Docker and containerized systems are not supported. Running Timeshift on such systems will have unpredictable results." | Read: the same |
| Debian 13 has Timeshift 24.06.6 and snapper 0.10.6 | True | Read: Debian's package index |
| snapper installs its own apt hook | True: `/etc/apt/apt.conf.d/80snapper`, only active when `/etc/snapper/configs/root` exists; `DISABLE_APT_SNAPSHOT` in `/etc/default/snapper` turns it off | Read: the package |
| Its snapshots are not in GRUB's menu | True: no `grub-btrfs` in Debian 13, and no snapshot script in `/etc/grub.d` | Read: package index, `grub-common` |
| `snapper rollback` assumes another layout | True: it changes the default subvolume, while Debian's GRUB and fstab name `subvol=@rootfs`, which wins | Read: snapper(8). Search: [bug-grub](https://lists.gnu.org/archive/html/bug-grub/2019-05/msg00009.html) |
| apt 3.0 in Debian 13; `why` since 3.1 | True: 3.0.4; `why` and `why-not` since 3.1.0 | Read: apt's changelog |
| `history-undo` and `history-rollback` since 3.2 | Nearly: added in 3.1.7, a development version, so 3.2 is the first stable one | Read: the same |
| Phased updates | apt supports `Phased-Update-Percentage` since 2.1.16. Debian's own archive does not use it; other sources may | Read: the same |
| Downgrades are not supported | apt_preferences(5): "downgrading a package can be risky". Treated as best effort | Read: the manual |
| apt can ask a snapshot service | Yes: `--snapshot ID` and the `Snapshot` field in a source, with the archive's own signatures | Read: sources.list(5) of 3.0.4 |
| restic 0.18, `--read-data-subset` takes n/t, a percentage or a size | True. Only n/t reaches every pack; the other two choose at random | Read: [manual 0.18](https://github.com/restic/restic/blob/v0.18.0/doc/045_working_with_repos.rst) |
| `tailscale status --json` may change | True: "this format has changed between releases and might change more in the future". `netcheck --format=json` prints the same warning | Read: [status.go](https://github.com/tailscale/tailscale/blob/main/cmd/tailscale/cli/status.go), netcheck.go |
| Tailscale in Debian 13 | Not packaged. It comes from the maker's own source | Read: package index |
| MCP 2026-07-28 is stateless, without GET stream and sessions | True. It also adds `server/discover`, the headers `Mcp-Method` and `Mcp-Name`, and `ttlMs` and `cacheScope` in list answers | Read: [changelog](https://github.com/modelcontextprotocol/modelcontextprotocol/blob/main/docs/specification/2026-07-28/changelog.mdx) |
| The Go SDK speaks old and new | True from 1.7.0: 2026-07-28, 2025-11-25, 2025-06-18, 2025-03-26, 2024-11-05 | Read: [README](https://github.com/modelcontextprotocol/go-sdk) |
| Samba user shares | `net usershare add NAME PATH [comment [acl [guest_ok=y or n]]]`. **Without an acl it is `Everyone:R`**, so Hearth always passes one. Debian's package creates the group `sambashare` and `/var/lib/samba/usershares` (1770) | Read: net(8), smb.conf(5), the package's install script |
| Debian and guests on user shares | Debian's smb.conf sets `usershare allow guests = yes`, against Samba's own default. Hearth always passes `guest_ok=n` | Read: the package |
| `smbstatus --json`, `testparm -s` | Both in Samba 4.22 | Read: the manuals |
| Flatpak overrides and the permission store | User overrides in `$XDG_DATA_HOME/flatpak/overrides`; `org.freedesktop.impl.portal.PermissionStore` has List, Lookup, SetPermission, DeletePermission, GetPermission and Changed | Read: flatpak-override(1), [interface](https://github.com/flatpak/xdg-desktop-portal/blob/main/data/org.freedesktop.impl.portal.PermissionStore.xml) |
| Conditional permissions | `if:PERMISSION:CONDITION` inside `sockets=` and `devices=`. Not in Debian 13's 1.16.6 | Read: [flatpak-metadata](https://github.com/flatpak/flatpak/blob/main/doc/flatpak-metadata.xml) |
| Homepage's variables | True: `{{HOMEPAGE_VAR_XXX}}`, and also `{{HOMEPAGE_FILE_XXX}}`, a file whose content is used | Read: [docs](https://github.com/gethomepage/homepage/blob/main/docs/installation/docker.md) |
| Homarr reads homepage labels only when `homarr.name` is missing | True, and never mixed. `homarr.href` is required too, and `homarr.hide` counts whatever its value is | Search: [docker-labels](https://homarr.dev/docs/integrations/docker-labels/) |
| Glance's `glance.id` and `glance.parent` | True | Read: [configuration](https://github.com/glanceapp/glance/blob/main/docs/configuration.md) |
| Homarr has no plain export | True: a ZIP with `db.sqlite` **and the encryption key** | Search: [backup](https://homarr.dev/docs/management/tools/backup/) |
| Heimdall has no documented export | **Wrong.** Settings, Export writes `HeimdallExport.json`, or a ZIP with the icons. Its fields are not described | Read: [README](https://github.com/linuxserver/Heimdall) |

## Corrections to the plan

1. Heimdall can be imported, from its own export file. The fields have to be read from its source and tested on a real export (R4).
2. `history-undo` first came in 3.1.7. Nothing depends on it.
3. Homarr: a label set counts only with both `homarr.name` and `homarr.href`.
4. A Samba share without an access list is readable by every account, so an explicit one is a rule (R12).
5. The old packages for a light point can come through apt's own `--snapshot`, which checks signatures. The build machine cannot reach snapshot.debian.org, so the tests use a local archive.
