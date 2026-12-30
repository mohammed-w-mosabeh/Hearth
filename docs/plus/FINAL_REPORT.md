# Eight features: final report

All eight features are built and part of Hearth 1.11.0. Home now answers "If this
machine broke now, what could you get back?".

## What was built

| Feature | In the menu | In a terminal |
|---|---|---|
| Restore points, light before every update and full before large ones | Restore points | `hearth restore`, `hearth-rescue` |
| Backups that test themselves, of your files and of the system | Backups | `hearth backups` |
| Config history of `/etc` with undo | Config history | `hearth config` |
| Updates explained | Updates | `hearth updates` |
| App permissions for Flatpak | App permissions | `hearth permissions` |
| Shared folders and Tailscale | Shared folders, Tailscale | `hearth shares`, `hearth tailscale` |
| AI clients, reading only | AI clients | `hearth ai`, `hearth mcp` |
| Launcher | Launcher | `hearth launcher`, `hearth open NAME` |

`AUDIT.md` lists every item of the spec with its file, its proof and the way to it.
The guides are in `docs/modules/`, in English and Arabic.

## What is proven only in virtual machines

They run without hardware acceleration, on four reference machines: ext4 with bind
mounts from `/home`, two Btrfs layouts, and UEFI with its own `/boot`.

- Making and going back to a full restore point, also from the boot menu and from
  recovery mode, and after power was cut in the middle.
- Backups on an NTFS stick, one that is pulled out and plugged in again, one that
  loses power in the middle, and a LUKS disk.
- The system's own backup, back to an app that runs again.

Nothing was tried on a real laptop. There, the firmware's keys for the boot menu
and the speed of a full point will differ.

## What is a stand-in

Nothing in the program is faked. In the tests, these stand in for the real ones:

- The model behind the AI programs. The programs themselves are real: Claude Code,
  Codex, Gemini CLI and ollmcp. Five others follow their documentation only, and
  the page says so.
- The documents part of Flatpak's portal (P-121). Flatpak and the store for
  permissions are real.
- Thirteen of the 35 Launcher cards, which were checked against the app's
  documentation. `CARDS.md` says which.
- Three versions of Tailscale's answers, made with its own types. One more version
  runs for real in the tests, with three devices and a control server of their own.
- The clouds. S3, REST, SFTP and rclone were tested against servers in the tests;
  no account was used.

## Decided for you

All are in `DECISIONS.md`. The ones you may want to change:

| Decision | Why |
|---|---|
| Hearth copies the system itself where the root is not Btrfs, in place of Timeshift (P-076) | Timeshift cannot be made safe beside Docker, and its restore cannot go on after a cut |
| No full point when apt runs in a terminal (P-083) | It would make apt wait for minutes; a light one is made |
| Databases stay as they are in a rollback (P-080) | Their data may have moved to a new format |
| Logs are off for AI clients at first (P-139) | They can hold anything, and strangers can write into them |
| The web search has no engine until you choose one (P-015) | Hearth should not pick a company for you |
| Homarr is not imported (P-042) | Its export is not documented |
| Purge keeps config history, points and backups, and says where they are (P-108) | It asks no question, since apt often runs without anybody to answer |

## Faults the checks found, now fixed

- A full restore could be led outside by a folder that was swapped for a link.
- After a hard power cut an NTFS stick kept the next backup from running.
- The pages that failed to load showed their message in a form the checks forbid; an
  old test cache had hidden it for three phases.
- `BUILD_LOG.md` has the smaller ones, phase by phase.

## Figures

| What | Measured | Budget |
|---|---|---|
| hearthd idle, everything on | 31.0 MB, 0.08% CPU | 40 MB, 1% |
| hearthd with its page open | 35.0 MB, 0.33% CPU at most (Home) | 60 MB, 3% |
| First page load | 305,577 bytes | 307,200 bytes |
| Largest new page | 34,220 bytes (Backups) | 40 KB |
| Largest program | 29.2 MiB (hearthd) | 30 MiB |

## GitHub's checks

There are no run links to give. GitHub started no check during
the build. Every phase passed the same checks on the build machine before it was
pushed: local gate passed, GitHub CI did not run.

## For you to do

`HUMAN_TODO.md` has the list in order of importance. On the real machine, first:

1. Open Settings > Launcher and import your old dashboard, or add your first address.
2. Run the first backup and save its recovery kit.
3. Read the readiness check on Restore points and make the first full point.
4. Print the rescue card.
