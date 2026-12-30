# Fusha: final report

Fusha is built, from the scan to the restore, and is part of Hearth 1.10.0. The
page is **Disk space** in the menu, or the keys `g v`.

## What it does

- Shows what fills the disk as a map and a list, named for what it is, and
  explains the difference to `df`.
- Finds what can go: build output of projects at rest, tool and browser caches,
  AI models, old installers, Docker, apt, the journal, core dumps, Flatpak, Snap
  and the Trash. Each says how it comes back.
- Cleans up only what was reviewed, and holds it for 3 days to take back.
- Speaks up when a disk fills: an alert with what can be freed, a row on Home,
  two actions for automations and `hearth space` on the command line.

`docs/modules/fusha.md` is the guide, and `AUDIT.md` lists every item of the
spec with its proof.

## What is not real

Nothing in the program is faked. In the tests, three things stand in for the
real ones: snapd and Docker's socket in the Debian container, and the network's
metered state. Docker is also tested against a real one (`make itest-docker`).

Not tried here: a laptop's own disk and home. The first scan only reads.

## Decided for you

All of them are in `DECISIONS.md`. The ones you may want to change:

| Decision | Why |
|---|---|
| Hugging Face models are held, not removed with `hf` (D-037) | Its command deleted another model that shared files |
| No permanent delete where a disk has no Trash (D-029) | It would be the one way to lose a file at once |
| The nightly scan is off (D-025) | It reads the whole home; Settings turns it on |
| Automations hold build output only after you allow it (D-057) | Nothing should move on its own by surprise |
| A named Docker volume goes only alone, its name typed (D-049) | It usually holds data |
| All of the old build cache is offered (D-051) | Docker's plain prune now removes next to nothing |

## Faults the checks found, now fixed

- On a full disk a file could be moved before its new place was noted.
- A cleanup's result was dropped if it could not be stored.
- A Trash date in a form the standard does not allow was accepted. It now counts as unreadable, so the item is treated as newer, never older.
- A restored item showed an internal code instead of words.
- Packages for every architecture that nothing needs any more were listed without a size, with a link that led nowhere.
- The link from Home or an alert opened no review when the findings answered after the summary.
- Letter shortcuts did nothing right after a box was ticked, because the box keeps the focus.
- Something held while the page was open showed "73 hours left" of 72.
- A finding had no details drawer, though the spec asks for one.

## For you to do

In order of importance; `HUMAN_TODO.md` has them too.

1. Get the checks running on GitHub. GitHub's own checks did not start, so there are no run links to give. Every
   phase passed the same checks on the build machine first.
2. Install the package; it needs your password.
3. Add the block of section 18 of the spec to `CLAUDE.md`, without its line on
   branches.
4. Upload `.github/social-preview.png` in the repository's settings.
5. Publish release 1.10.0: the commands are in `HUMAN_TODO.md`. The build machine may not push tags.
6. In the repository's About box add the topics `disk-usage`, `disk-cleanup`, `developer-tools` and `storage`. The build machine may not write them.
