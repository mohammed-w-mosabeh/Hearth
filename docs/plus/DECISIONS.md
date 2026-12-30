# Decisions

Made while building [`docs/specs/plus.md`](../specs/plus.md). Newest last.

- **P-001 Start condition.** All Fusha phases are on `main` (e29df12). Only the tag and the GitHub release of 1.10.0 are missing, because the build machine may not create them. That is a step for the owner and not an open phase, so the work starts.
- **P-002 Branch and merging.** Work happens on the session's branch. `main` moves by a plain fast-forward push after a phase's gate, as for Fusha. No pull requests: `gh pr` is on the deny list.
- **P-003 Launcher code.** It extends `internal/homepage`, which owns the tiles, their checks and icons. `internal/launcher` is an older package that opens the login link and keeps its name.
- **P-004 Lazy pages.** Each new page is a chunk of its own, with its strings, loaded on the first visit. Existing pages stay where they are.
- **P-005 Machines.** The reference machines are built from the Debian 13 system of `test/vm/build.sh`, by `test/vm/layouts.sh`. Their disks are sparse files, and the nearly full root of L1 is reserved space that was never written.
- **P-006 Prototypes** live in `web/src/design` (page `web/design.html`), the place Phases 9 and 10 used. A check keeps that folder out of the shipped bundle. `test/e2e/design/plus.mjs` takes the pictures.
- **P-007 Heimdall** can be imported (its own export file), unlike the prompt assumed. Its fields are read from its source in R4.
- **P-008 Icon collection: Dashboard Icons** (Apache 2.0). Nothing of it is shipped; hearthd fetches the one icon the user picks and keeps it. The built-in set stays Hearth's own drawings.
- **P-009 Arabic names.** Launcher: بوابة التطبيقات. Recovery: الاستعادة. Restore point: نقطة استعادة. Backups: النسخ الاحتياطية. Config history: سجل الإعدادات. AI access: وصول الذكاء الاصطناعي.
- **P-010 Facts not read at the source.** The build machine cannot open every project's site. `docs/research/plus/` marks each fact as read or taken from a search extract, and the second kind is checked again in its phase, with the real program where it can run here.
- **P-011 New root methods,** planned before any code. Names and parameters may be corrected in their phase; a method that is not listed here needs an entry first. IDs are looked up in what the broker itself stored. "No keep" is polkit's `auth_admin`: the password is asked each time.

| Method | Parameters | Checked by the broker | Polkit | Why root |
|---|---|---|---|---|
| `config.snapshot` | none | One at a time, at most one in 5 seconds | no question | Reads `/etc`, writes the 0700 store |
| `config.history.read` | kind of view, snapshot ID, entry ID, page | IDs exist in the store; content is masked before it leaves | no question | The store is root's |
| `config.search` | text up to 200 bytes, page | Literal text, masked results, time limit | no question | The same |
| `config.undo` | snapshot ID, 1 to 500 entry IDs, side (before or after that snapshot), hash of the preview | Not on the refused list, file unchanged since the preview, checker passes | no keep | Writes `/etc` |
| `config.merge` | entry ID of the waiting file, `mine` or `package`, hash of the preview | The same | no keep (the same action) | The same |
| `updates.repair` | none | dpkg really was interrupted, no other apt runs | no keep | `dpkg --configure -a` |
| `updates.unattended` | none | | no question | Added in R6. The log of unattended-upgrades is for root and `adm` only; the answer is time, outcome and at most a few of its lines |
| `restore.ready` | none | | no question | Sizes of root's folders, mounts |
| `restore.setup` | hook yes or no, how many to keep (R8: ID of an offered place) | Number in range; place is on the broker's own list | keep | Writes root's settings and the flag apt's hook asks for |
| `restore.list` | none | | no question | The folder is root's |
| `restore.read` | point ID | Point exists | no question | The folder is root's; package names, versions and unit names, log lines masked |
| `restore.create` | trigger, names of packages, ask, yes or no to a download | Names are package names out of dpkg's list, space rules, one at a time, 12 a day | light: no question; full (R8): no keep | Saves packages of any owner into root's folder |
| `restore.check` | none | An update waits to be looked at | no question | Starts the unit that compares services and ports |
| `restore.preview` | point ID, names of packages to include | Point exists | no question | Reads the point, asks apt for a simulation |
| `restore.rollback` | point ID, the same names, hash of the preview | Preview still true, package rules, every saved file still has its SHA-256 | no keep | Installs and removes packages, restores the system |
| `restore.pin` | point ID, yes or no | Point exists | keep | Changes root's list |
| `restore.delete` | point ID | Not pinned, not the newest healthy one | keep | Deletes root's files |
| `backup.system.setup` | target from the closed kinds, with fields checked per kind | Local, S3-compatible or REST; not on the source's disk without a yes | no keep | Holds root's password |
| `backup.system.run`, `backup.system.test` | none | Set up, one at a time | no question from the schedule | Reads the archives of apps |
| `backup.system.restore` | run ID | Run exists; writes only where the app restore looks | no keep | Writes there |
| `backup.system.password` | none | | no keep | Shows the recovery kit |
| `backup.system.status` | none | | no question | State of root's folder: runs, tests, apps' names, no password and no keys |
| `backup.system.kept` | the end of the password | Equal to the stored one | no question | Marks the kit as saved and starts the first run |
| `backup.system.seen` | none | A run was unusual | no question | Lets old runs be deleted again |
| `backup.system.mend` | none | Set up, one at a time | no keep | Drops what is damaged from the repository and stores it anew |
| `backup.system.forget` | none | | no keep | Deletes root's settings, password and keys; nothing at the target |
| `samba.status` | none | | no question | `smbstatus` needs root |
| `samba.enable_user` | none: the calling user | Samba is installed | no keep | Joins `sambashare` |
| `samba.set_password` | the password, by itself | Length, no line breaks; for the calling user only; never stored or logged | no keep | `smbpasswd` for a new user |
| `restore.full.list`, `restore.full.preview` | none; point ID | Known form of ID; point exists | no question | The folder is root's; every file of the system is compared |
| `restore.full.ready` | ID of an offered place, yes or no per bind mount | The place's ID and the mounts are ones the broker found itself | no question | Sizes of root's folders, mounts, disks |
| `restore.full.setup` | on, automatic, how many, place ID, yes or no per bind mount | As above, number in range | keep | Writes root's settings, the boot menu, snapper's settings where there are none |
| `restore.full.auto` | trigger `update`, names of packages | Setup allows it, the update is deep or large, one a day | no question | Copies the system into root's folder |
| `restore.full.create`, `restore.full.pin`, `restore.full.delete` | trigger `manual`; point ID, yes or no; point ID | One at a time, space rules; not pinned, not the newest healthy one | keep | Writes and deletes root's files |
| `restore.full.rollback` | point ID, hash of the preview | Preview still true, a kernel in `/boot` has its modules, room, every file's SHA-256 | no keep | Restores the system |

The long ones (`restore.create`, `restore.rollback`, `backup.system.*`) only start a systemd oneshot unit. The Launcher, Flatpak permissions, Tailscale and MCP need no root method.

## R2: Launcher

- **P-012 Names in the code.** The package stays `internal/homepage` and the table `homepage_tiles`; routes, live topic and page are called `launcher`. The old `/homepage` routes are gone, because only Hearth's own page used them.
- **P-013 A state for certificates.** The prompt's list has none that fits a page that answers with a certificate the system does not trust, so there is `warn`, "certificate problem". It counts as reachable for opening.
- **P-014 Accepting a certificate** pins one SHA-256 fingerprint for one service (S27). There is no "ignore certificates".
- **P-015 Web search has no engine set.** Choosing one for the user would send what they type to someone they did not pick.
- **P-016 Redirects.** A service that sends visitors to another host is up, and the tile names that host. Hearth does not ask it.
- **P-017 `/go/<name>`** answers with Hearth's page, which opens the service. The session key lives in the page's storage, so the server cannot tell at that point who asks, and it should not tell anyone the address.
- **P-018 Down means twice.** In the background a service is called down after two failures in a row, and not within 30 seconds of a wake-up or a change of network. Checks open a new connection each time.
- **P-019 A state belongs to what was asked.** It is dropped when the address or the kind of check changes, and when a service is deleted. The browser tests found a new service showing the state of a deleted one with the same ID.
- **P-020 Settings file version 2** carries hosts, services and search settings. Version 1 files still import.
- **P-021 What counts towards the page budget.** The 300 KB are what the first load fetches: the files `index.html` names, and the charts. A lazy page has its own limit of 40 KB gzipped, and one language of strings is loaded, not two.
- **P-022 Home** shows the first 12 services as a compact row. Favourites replace that in R3, and so does arranging by drag; until then the menu of a tile moves it earlier or later.

## R3: Arrange, icons, take it with me

- **P-023 Groups and pages are names.** They live in one setting, `launcher.layout`, so the settings file carries them and an old file without it still imports. A group a service names but the layout does not is shown after the others.
- **P-024 One request saves a whole layout,** `PUT /launcher/layout`. Edit mode keeps every step in the browser, so Cancel sends nothing, and the undo after Done sends the layout from before.
- **P-025 The icon search fetches up to 12 pictures,** not only the chosen one as P-008 said, because one cannot choose an icon unseen. They come when the user presses Search, from hearthd. Those not chosen leave the database after a day; the copies on disk are capped at 400.
- **P-026 The app's own icon first.** The look at a new address takes it from the same address. The built-in drawing stays one click away.
- **P-027 The browser shrinks the background picture** before it sends it, so that a photo of 50 megapixels never fills hearthd's 40 MB. hearthd still checks size and format and encodes it anew.
- **P-028 Dimming counts colours, not an average.** Every colour in the picture is tested against all five text colours, in the theme in use. A busy picture is therefore dimmed a lot.
- **P-029 `hearth open` is not counted** in "most used": it uses a read-only token, and that token must not write.
- **P-030 The settings file leaves uploaded icons and the background behind,** as version 2 already did for icons. The page says so.
- **P-031 Exports are made in the browser** from what the page already has. Hidden services and helpers stay out, as on the page.
- **P-032 Weather** needs a place, a name typed and picked from a list. Hearth never asks where the machine is.
- **P-033 The first load is one file.** The bundler moved what lazy parts share with the first page into files of their own, which compress worse: 302,937 bytes against 300,439 in one file. `vite.config.ts` now keeps everything the entry needs together.

## R4: Find, import, live cards

- **P-034 Keys live in a file, `launcher-keys.json`,** mode 0600 beside `channels.json`, not in the database. No copy or export of the database can then carry one (S28).
- **P-035 Numbers have a live topic of their own,** `launcher.cards`. A page without numbers causes no request, and neither does a closed one.
- **P-036 Two exceptions to "GET only".** Pi-hole, qBittorrent, FreshRSS, Navidrome and Nginx Proxy Manager sign in with a POST, and Transmission reads its statistics with one. Only the built-in files can say so; the custom card has no field for it.
- **P-037 Uptime Kuma** offers its keys only Prometheus text. The card reads a published status page, which needs no key.
- **P-038 YAML** is read with `go.yaml.in/yaml/v3`, the maintained continuation of the usual module. Limits on depth, nodes and aliases are counted before anything is unfolded. An error names the line, never its content, because the line may hold a key.
- **P-039 A preview stays in hearthd for 15 minutes,** in memory. The page gets names of keys and sends back numbers of rows, so a key makes no round trip.
- **P-040 Icons of an import** are fetched only when the box is ticked, because that asks a server outside.
- **P-041 Labels.** One tool's labels per container, never a mixture. The widget labels of Homepage are not read, because they hold keys.
- **P-042 Homarr** is not imported: its export is not documented (facts, row 36). Its labels are read.
- **P-043 Which cards met the real app** is in [`CARDS.md`](CARDS.md), and a test keeps it equal to the data files. `ghcr.io` does not deliver here, so the same images, by digest, came from Docker Hub.
- **P-044 Page sizes are counted from the build's own list** of what each part loads, styles and strings included. The count by file name missed a style that two parts share.

## R5: Config history

- **P-045 One undo for a file, a change and a date.** `config.undo` takes the snapshot, the entries and a side: "old" undoes what the snapshot recorded, "new" brings back the state the snapshot saw. So "bring back the file of this date" needs no method of its own.
- **P-046 `config.merge` is a method of its own,** because a waiting `*.dpkg-dist` is settled by writing one file and removing another. It shares the polkit action with undo.
- **P-047 A masked hash.** A file whose content is not kept is recorded with size, times, mode and owner, and with no hash: the hash of a short secret can be guessed.
- **P-048 Root-only files are not kept unless on the reviewed list** in `internal/confhist/secrets.go`. sudoers is on it. New names are added there, with a test.
- **P-049 Masked by the name in front of a value,** and for words like "password" without one only where a comment does not explain. A fuzz test plants a value behind every kind of name. Rather one line too many masked than one too few; the page says that a line is masked.
- **P-050 Causes are matched in time.** dpkg's log and the hooks name a package, the broker records when it wrote, hearthd adds what it asked systemd to do, and the journal says who was root. Where a package owns the path the page says "Package"; where the change only fell into dpkg's time it says "While packages were changing". Else "Cause unknown".
- **P-051 Checkers see the result before `/etc` does.** `hearth-config-check.service` lays the new files over `/etc` in a mount namespace of its own and runs the checker there. A program that already fails on the files of now does not block an undo, except for sudoers: a broken sudoers file locks the owner out.
- **P-052 The package's default** comes from apt's cache, or `apt-get download` as the user, so apt checks the signatures. One file is read out of it by a worker with a memory limit, in a unit of its own.
- **P-053 "Reload" is a new unit action,** `unit/reload`: systemd's reload, or a restart where a running service cannot reload. There was only restart before.
- **P-054 The page is in a new group, Recovery.** The group's headline follows in R7, when there is a restore point to speak of.
- **P-055 Snapshots around the broker's own writes** are taken by a list of methods, and the broker does not start if a name in it is wrong. fixd asks for one before it applies or reverts a fix.
- **P-055a Patterns are compiled at their first use** (`internal/lazyre`). R5 measured 41.0 MB idle against a budget of 40. Some 360 regular expressions were compiled at start and stayed in memory, most of them for pages nobody had open. Now idle is about 31 MB. A test of each program compiles them all, so a wrong one still fails the build, and `check-forbidden.sh` refuses new ones at package level.

## R6: Updates explained

- **P-056 Two workers, not a service that parses.** `hearthd updates-look` and `updates-check` run as background units of the user with a memory limit. hearthd reads one small JSON file from each. Between looks nothing runs.
- **P-057 One reason per package, in a fixed order:** no source, held, pinned, phased, needs packages added or removed, blocked, only in a source apt does not choose from, only in a source that is off. What is up to date but still runs its old version comes after those.
- **P-058 Every kept-back package is simulated by itself.** apt 3.3's `dist-upgrade` no longer removes anything, so one simulation of everything says less than it did. The chain is followed through apt's own sentences in the C locale.
- **P-059 The check of sources has a folder of its own.** `apt-get update` runs as the user, with a settings file Hearth writes, into Hearth's data folder. The system's lists and cache are not touched, and apt's hooks are cleared for it.
- **P-060 `updates.unattended`** is a second broker method, because the log cannot be read otherwise. It takes no parameter and reads one fixed file through no link.
- **P-061 Repair keeps settings files.** `dpkg --configure -a` runs with `--force-confdef --force-confold`, since nobody can answer a question there. The package's version is left beside the file, and Config history shows it as waiting.
- **P-062 Download is a step of its own,** `package/download`, so a failure there leaves the system as it was. PackageKit asks for the password once, at the installation. The preview is made again after the download, and the installation goes on only if it is the same.
- **P-063 A changelog comes from the source first,** and NEWS.Debian from the package itself, because no source publishes it alone. That fetches the package, so it is a button with the size on it.
- **P-064 Mixed releases** are judged only among sources that say they are Debian. Third-party sources use the names of releases as they like.

## R7: Light restore points

- **P-065 A point is created by a POST, not an action.** It changes nothing the user has, so it needs no preview and no question. Setup, pin, delete and rollback are actions, with the audit log and the rules that go with it.
- **P-066 What is never taken back** is decided by the source package, so libraries built from the same source as libc6 or systemd stay too. Databases are a second list. The user may choose those by name, because their old version may not read data the new one has changed.
- **P-067 The archive of a past day.** A version was in the archive on the day it was installed, so that day is asked, at most three days per point. apt does it (`--snapshot`) and checks the signatures. Where apt is too old for that, the version is packed from the installed files.
- **P-068 Packing is written here.** `dpkg-repack` is another dependency that needs fakeroot and is slow for hundreds of packages. The packer writes ar and tar with Go's library and dpkg reads the result back in the tests. Such a package has settings files as they are now, not as shipped.
- **P-069 The hook sleeps until asked.** It is installed with the package, but without the flag file it only reads apt's text away. That way consent changes no file in `/etc`.
- **P-070 The look is started by apt** after packages changed, so it also happens when hearthd or the browser is closed. It looks twice, 8 and 33 seconds after dpkg is done, and the second look counts, because services restart meanwhile.
- **P-071 A rollback reads no package source.** Only staged files are installed, and apt is given empty source lists. A dependency that would have to come from somewhere else makes the simulation fail, and the page says so.
- **P-072 Twelve points a day on request.** Otherwise a program running as the user could push good points out of the store. The hook's points do not count.
- **P-073 The message on Home goes** when everything named works again, after a rollback, or after seven days.
- **P-074 "Start the previous kernel"** comes with R8, which reads the boot loader anyway. Until then the preview says to choose it in the boot menu.
- **P-075 Config history waits 20 seconds at most,** down from 60, around apt. A pass takes well under a second.

## R8: Full restore points and hearth-rescue

- **P-076 Hearth's own copy instead of Timeshift** where the root is not Btrfs. Three things in Timeshift's source and README cannot be made safe from outside: it leaves out only `/var/lib/docker/*`, not a data-root elsewhere, and says that Docker is not supported; its restore ends in a restart nobody confirmed; and a restore that was cut off cannot be continued. The copy is behind the same interface as snapper. An existing Timeshift setup is not read or changed.
- **P-077 How the copy works.** One folder per point, files that did not change are hard links to the point before, with a list of SHA-256 sums. A point is written under another name and renamed at the end, so half a point is never offered.
- **P-078 snapper on Btrfs,** also on Debian's `@rootfs`. An existing setup is used as it is; without one, Hearth makes the usual one and turns its hourly snapshots off. Going back copies the files that differ out of the snapshot into the present root. The subvolume keeps its name and its nested `.snapshots`, so neither fstab nor the boot loader changes. The replaced state is a snapshot of its own for 7 days.
- **P-079 What is never in a point:** home folders, `/srv`, `/media`, `/mnt`, containers' and virtual machines' data wherever they are configured, databases, logs, caches, the journal, Hearth's own store. Going back leaves them as they are and the page says so.
- **P-080 Databases stay too.** A database's files from last week under today's applications are data loss. Applications in Docker have `stack.backup` for theirs, which R10 carries to another disk; for a database on the system itself the page says that it stays.
- **P-081 A start of its own for the rescue.** Debian without a root password cannot enter recovery mode, and a broken C library stops it for everyone. So the boot menu gets an entry that starts `hearth-rescue`, a static program, in place of the system. Anyone at the keyboard can use it, as they can already edit GRUB's entries; it can only go back to points that exist, and asks for `YES`.
- **P-082 A cut in the middle** is remembered before the first change. Every step can be done again, so the same command finishes it, from the page, from recovery mode or from the boot menu.
- **P-083 No full point in apt's hook.** It would make apt wait for minutes. Updates in Hearth make one when they are deep (kernel, libc6, systemd, desktop, graphics, boot loader) or larger than 50 packages, once a day at most.
- **P-084 Saved package files move** to the disk with the full points. The light points keep their path through a mount unit, so their units need no access to another disk.
- **P-085 The restart is asked for separately.** After going back the page shows a button. Nothing restarts by itself except the rescue started from the boot menu, which has no system to return to.
- **P-086 dpkg's readers are a package of their own** (`internal/dpkgdb`). Through `internal/discovery` the broker and `hearth-rescue` carried a database engine; without it they are 4 MB smaller.

## R9: Backups of files

- **P-087 restic and rclone are Debian's programs,** called with fixed arguments and asked for JSON. They are only suggested by the package; the page offers to install them through the normal package flow. No new Go module.
- **P-088 The work is done in a unit of the user's own,** `hearthd backup-work`, at the lowest priority and with a memory limit. hearthd cannot read all of home or write to other disks from its sandbox, and this way a run goes on when hearthd restarts. No root method was needed for this phase.
- **P-089 Keys in a file of their own,** `backup-keys.json` in the configuration folder, 0600, like the Launcher's. The database is copied and exported; this file is not. The recovery kit has the repository's password and not the cloud's keys, and says so.
- **P-090 The password is 32 letters and digits** without the ones that look alike, 160 bits. The last 8 are typed back, because the end of a line is what a bad copy loses.
- **P-091 hearthd's own folder is in the backup,** except the folder with work files and restic's cache. It holds the Launcher and all settings. The key file is in it too: whoever can open the repository already has its password.
- **P-092 "The same disk" is found through sysfs,** from the device of the folder down to the physical disks, through partitions, LUKS, LVM and RAID, and through the mounts of Btrfs. Where it cannot be found out the page says that it does not know. The user can go on after a yes, since it still helps against a deleted file.
- **P-093 A target inside the source** is refused by the path and again by the folder itself (device and inode), so a bind mount cannot hide it.
- **P-094 What counts as unusual:** at least 200 files and a tenth of all, and more than five times the median of earlier runs, or half of everything while there is no history. Then nothing is deleted until the user has looked. The numbers are a compromise between a big clean-up and a program that encrypts slowly; retention keeps months in any case.
- **P-095 A cut is no alarm.** The next run removes stale locks (never one of another living program) and goes on; restic uses again what was stored. Offline, unplugged and cut runs become a message only when they last for 3 days, or 14 for a disk that is plugged in now and then.
- **P-096 What git tracks is always stored,** even inside a folder that a rule calls rebuildable. A repository git cannot read is stored whole.
- **P-097 Plain HTTP is allowed with a warning,** because a restic server at home often has no certificate. The files are encrypted anyway; the server's own password is not.
- **P-098 SFTP uses the user's ssh keys and known hosts.** Hearth never accepts a host key by itself and asks for no password: ssh runs in batch mode.

## R10: Backups: restore and self-test

- **P-099 One code for proof and saving,** `internal/proof`, for the user's backup and the system's. So a test means the same in both.
- **P-100 "Proven" needs a restore.** The headline counts from the last sample or rehearsal that passed, not from a run or a structure check.
- **P-101 A slice at a time.** One of n slices of the data is read each week, so that all of it is read within the weeks the user picked. A flipped byte is found when its slice comes, at the latest after one round; the page shows how far the round is.
- **P-102 A canary file** goes with every run and is in every sample, so a sample is never empty and never only of files that changed since.
- **P-103 Damage is told apart from absence.** A wrong password, a missing repository or a server that is away have their own words. A place that cannot be reached means "did not run", not "failed".
- **P-104 Repair** reads all data at the target first, since a test stops at one slice and a target with one bad pack often has more; it forgets the damaged packs and runs again, so what is still on the computer is stored anew. What only old runs held is lost and named; hence the typed word.
- **P-105 The system's kit** is shown after the password each time, not once only: a kit that can be opened again is worth more than one more secret to lose, and polkit guards it.
- **P-106 Archives are never replaced** by a restore. A newer one of the same name could be the only good one.
- **P-107 A fixed folder, `hearth-system-backup`,** on a disk named by its UUID. Root writes to no path that a page chose, follows no link there and uses a mount only below the folders where disks are usually put (`/media`, `/run/media`, `/mnt`, `/srv`, `/data`, `/backup`, `/backups`).
- **P-108 Purge removes the system backup's password** with Hearth's state and says that from then on only the kit opens it.
- **P-109 The app's restore is offered in place.** After the archives are back, the Backups page shows the app's own restore, also for an app this computer no longer knows.
- **P-110 Where it is tested.** Damage and the kit in `make itest`; the kit in a second container that never had Hearth (`test/itest/kit.sh`); an app with a real Docker, its loss and its return in a virtual machine (`test/vm/tests/system-backup.sh`), since the test container has no real Docker.

## R11: Flatpak permissions

- **P-111 No root method.** User overrides also count for apps installed for everybody, so nothing here needs a password. An administrator's override is shown, not changed; a user's override wins over it.
- **P-112 Hearth reads the files itself** instead of parsing `flatpak info`: it needs to know which level a right comes from, and the output of the program does not say. The order of the levels and the meaning of `!`, `host:reset` and modes were read from Flatpak 1.16's documentation and behaviour; no code was copied. The container test compares with `flatpak override --show` and with a real sandbox.
- **P-113 The override file is edited line by line.** Comments, order, variables and keys that are unknown stay. `flatpak override` would rewrite the file and could not undo to the exact bytes.
- **P-114 Writing goes through a unit of the user's own,** because hearthd sees the home folder read-only. One command, one file, a compare before the write.
- **P-115 Verdicts.** "Not really sandboxed" needs a real way out: write access to home or to something the session starts, the whole session bus, Flatpak's or systemd's service, or a container service. X11, all devices and keys are exceptions, not a way out. The network, sound and single folders are shown but do not count against an app, or every app would look bad.
- **P-116 The microphone is a side door of sound.** PulseAudio's connection has no separate right for recording; the page says so where the user looks for the microphone, and does not call the app badly contained for it.
- **P-117 Only a closed list can be added** to an app: known rights and the usual folders, folders as read only first. A free path would be a value from the browser that ends in a file; Flatseal is there for that.
- **P-118 New rights are compared with the app's own metadata,** not with the overrides, so the user's own changes never raise the alert. The first look at an app is silent. A right counts as new until the user has looked or another update takes it away.
- **P-119 Undo is per change and newest first for the same right.** An older one can be undone once what it left is there again. Nothing is merged.
- **P-120 A rights change is not asked about** unless it opens a way out: it is one switch, listed and undone with one click. Going back to the defaults and stopping an app are asked about, since they take away the user's own work.
- **P-121 The documents portal is tested against a stand-in,** since the test container has no FUSE; the permission store and Flatpak are the real ones.

## R12: Samba and Tailscale

- **P-122 No root method makes a share.** `net usershare` works for a member of `sambashare`, so root is needed only for what a user cannot do: join the group, set a password, and read who is connected.
- **P-123 Samba's part of the broker is behind a socket of its own** (`hearth-samba.socket`), since `smbpasswd` needs its databases writable and the password on standard input. A oneshot unit started by name could get the password only through a file.
- **P-124 A share always carries its list and `guest_ok=n`.** Without a list `net usershare` lets everybody read, and Debian allows guests in user shares.
- **P-125 Keys are looked for before sharing,** by name and, for `.pem` and `.key`, by content, in the whole folder. After two million entries or 20 seconds the folder is refused, not shared unlooked. What is put there later is not watched; the page says what the rule is.
- **P-126 The test runs from this computer to its own address on the network.** It proves name, password, folder and that guests stay out. It does not pass the firewall, and the page says so; the container test uses a second network for that.
- **P-127 A new login is a step of its own.** Linux gives a running session no new group. Hearth looks at its own process, not at the list, before it says a share can be made.
- **P-128 tailscaled's socket instead of `tailscale status --json`.** It is the same answer without starting a program of 24 MB inside hearthd's memory limit. Both requests are readable for every user of the machine and change nothing.
- **P-129 Three versions of Tailscale's answers** (1.58.2, 1.82.5, 1.106.8) were made with Tailscale's own types at those versions and are in `internal/tailnet/testdata`. `test/itest/tailnet.sh` runs the real programs (1.104.7) with three devices and a Headscale server (0.29.9) of the test's own, all on the container's loopback; they are built from pinned sources in a Go module of their own, so nothing of them is in Hearth's.
- **P-130 Other people's names are removed by the server,** so that a screenshot, a report or an MCP answer cannot have them by accident. A device with a tag belongs to nobody and keeps its name.
- **P-131 The QR encoder is our own,** 150 lines for short texts (versions 1 to 10, level M), compared cell by cell with a known encoder at every length. A library would be a new dependency for one picture.

## R13: AI clients (MCP)

- **P-132 The official Go SDK,** `github.com/modelcontextprotocol/go-sdk` 1.9.1. The protocol changed its handshake twice in a year; the SDK speaks the current version and four older ones. It brings `jsonschema-go`, `segmentio/asm` and `encoding`, `uritemplate`, `golang.org/x/oauth2`, `x/sync` and `x/time`; Hearth uses none of its sign-in code.
- **P-133 The binary budget is 30 MiB.** `hearthd` is 30,556,284 bytes with the SDK, 29.1 MiB of the "30 MB" in CLAUDE.md. Read as 30,000,000 bytes it would be over. Nothing in the repository measured it before; the figure is in the gate's report from now on.
- **P-134 Reading is enforced twice.** Imports alone would not notice a `GET` route that starts something. So the context of such a request carries a mark (`internal/readonly`), and the broker client and the actions refuse by it.
- **P-135 No browser origin at all,** not even Hearth's own page. "Test connection" asks through the API instead. That closes the door for a page that finds a way to look like Hearth.
- **P-136 The command is the first choice,** also for programs that can use the address: the token then stays in Hearth's file. Its text always names the client, so that a second client does not change what the first one is.
- **P-137 One file for each token** and only hashes in memory. The bridge reads the file by the client's ID.
- **P-138 Placeholders come from a key** of this installation: the same name is the same word every time, and different on another computer. Names are those of the accounts, the computer, the Wi-Fi and people in Tailscale, plus what has a fixed form. A name that only turns up in a log line can get through; the page says so.
- **P-139 Logs are off at first,** since they can hold anything and are where a stranger can write.
- **P-140 The Launcher's tool tells the last known state** with its time. It opens no address, so an AI client cannot make Hearth knock at a server.
- **P-141 Real clients without an account.** `test/mcp/run.sh` puts a small stand-in for the model on loopback, which asks for one tool. The Inspector 2.20.0 (both protocol modes, both transports), the Python SDK 2.1.1 (both), Claude Code 2.1.358, Codex 0.180.0, Gemini CLI 0.74.1 and ollmcp 0.35.1 list the tools and call one. Claude Desktop, Cursor, VS Code, LM Studio and Open WebUI are marked "from the program's documentation only".
- **P-142 Open WebUI** speaks only HTTP and usually lives in a container, whose 127.0.0.1 is its own. The way is the host's network for that container. Hearth is not opened to the bridge.
- **P-143 Programs pass on few variables** to a command they start, `XDG_CONFIG_HOME` not among them. With an unusual config folder the command says that there is no such client; then the variable has to be in the client's own settings.
- **P-144 One reader for everything that sums up.** The `hearth` commands ask the same tools as an AI client, with real names, since the reader is the user; secrets stay masked. The MCP server need not be on. `internal/areas` reads only the closed list of routes.
- **P-145 A read-only token reaches the eight areas in brief** (`/areas/<name>`), not the pages' own routes: those carry keys' names, layouts and more than a command prints.
- **P-146 A service is named by its name in triggers and steps,** as in its alerts. An ID would survive a rename, but the alert's incident and the dry run know only the name. A name that two services share is refused.
- **P-147 "Came back" needs a look.** A service that is deleted, paused or not looked at yet since hearthd started has not come back. The dry run replays from the incidents of the alert "Service down".
- **P-148 Never in an automation:** every action that goes back to an earlier state, and what deletes what it needs to: rollback, undo, restore, replace, delete, forget, mend, unpin. A test reads the real registry, so a new action with such a name fails until it is on the list.
- **P-149 A light point by automation takes no questions.** Over 200 MB, or where data is counted, it is made without the package files that would have to be downloaded, and says so on its row.
- **P-150 Weights in the health ring:** a failed test of a backup 20 (at most 40), no proven restore in 14 days 10 (20), a Launcher service that is down 10 (20). A failed test weighs more than a missed run, because the backup exists and may not work. A machine without any backup is told by the headline and is not counted: having none is a choice, and the ring would start every new installation in the red.
- **P-151 The headline is on Home and on the three pages** of Recovery, always computed the same way. Only a restore that was proven counts for files; a run alone does not.
- **P-152 `Ctrl K` leads to the page** where a thing is done and does nothing itself, so a wrong Enter costs nothing.

## R15: Security review

- **P-153 IDs before the password.** The broker looked an ID up only after the administrator had typed the password. No harm came of it, but a program of the user's could raise password dialogs for things that do not exist, and people who see many of them stop reading. Now `config.undo`, `config.merge` and every `restore.*` method with an ID look it up first; for the first two the plan is made again and its hash compared first as well. The hash of a rollback is still compared after the password, by the unit: making that plan asks apt for a simulation or compares every file of the system, which nobody should be able to start over and over.
- **P-154 A disk that is there and does not open** has a code of its own and counts as trouble at once. Before, it looked like a disk that is not plugged in, which is no trouble for two weeks.
- **P-155 Hearth's own test file is not counted** as a changed file of a run, so "0 changed" means what the user thinks it means.
- **P-156 No bigger scanner in the repository.** The secret scan is a section of the container test with values of its own. It knows exactly what it planted, and a leak names its place.
- **P-157 Full restores name files through open folders.** The review found that copying and restoring used plain paths. The user of a service, who owns a folder below `/var/lib`, could have swapped it for a link in the middle of a restore and had root write a file of their choice elsewhere. Now every parent folder is opened one step at a time without following links, and rights are set on the opened file. Tests swap the folder while a point is made and between the preview and the writing; they fail on the code from before.
- **P-158 Points on a disk without encryption** are named as a risk in the readiness check, since they hold `/etc` with its secrets. They are not refused: a second disk inside the case is the best place for most, and it is as safe as the root disk beside it.

## R16

- **P-159 A lock that cannot be removed does not stop a backup.** After a hard power cut an NTFS disk listed restic's lock and then said that it was not there. Storing goes on, since restic lets several runs store at once. Cleaning up old runs and the tests need the repository for themselves, so restic refuses them, and the page says to check the disk.
- **P-160 The release is 1.11.0,** the next minor version after 1.10.0.
- **P-161 Pictures for the guides** come from `test/e2e/design/plus-shots.mjs`, on invented data, in both themes and languages; it also runs axe on each page.
- **P-162 A newer image on a tile** comes from the check that Applications already makes. The Launcher asks no registry of its own.
- **P-163 Hearth gives back pages of its own program that it no longer needs.** `test/e2e/design/budget.mjs` measures with everything on: 40 services with checks, AI clients, 20 automations, then each new page open. The first runs stood at 39.0 and 40.3 MB of 40 with no page open. 26 MB of that were pages of the program file, needed once at the start or to send the web page to the browser. `internal/trim` looks once a minute and returns them; what is needed again is read again. The budget was not raised.
- **P-164 A question without an answer does not end the wait for a job.** The machine test failed once: under load, systemd did not answer one of the broker's questions within five seconds, and the page called a full restore failed that was still running. The broker now opens a new connection and asks on for two minutes; the unit goes on in any case. The test plays six ways in which this can go.
