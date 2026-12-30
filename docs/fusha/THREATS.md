# Fusha: threat model

What Fusha could be made to do wrong is one thing: delete, move or reveal
something its owner did not choose. This page lists who might try, what
stands in the way, and the test that shows it. The rules themselves are
S16m to S16t in [`SECURITY-INVARIANTS.md`](../SECURITY-INVARIANTS.md).

## What is trusted

- The owner at the page or the terminal, with the session key.
- The kernel, systemd, polkit, `apt-get`, `journalctl`, Docker's engine.
- Hearth's own binaries and the catalog inside them.

Everything else is data: file and folder names, project files, `.hearth-keep`,
Git repositories, Docker names and labels, `/proc` of other programs, and the
answers of tools. A program that already runs as the owner can delete the
owner's files without Fusha, so the aim there is not to stop it but to never
do its work for it: not outside the home, not as root, not on files the
preview did not show.

## Attackers and what they meet

### A web page the owner has open

It wants the browser to send Fusha a request.

- Hearth listens on `127.0.0.1` and checks `Host`, `Origin` and a session key
  that is in no cookie (S1 to S4). A page elsewhere has none of the three.
- No request holds a path. The browser names findings of the last scan, then a
  stored plan. A token is bound to a hash of every step, used once, and valid
  for ten minutes.
- Names from the disk are shown as text under a strict CSP.

Tests: `TestPlansThatAreRefused`, `FuzzRequests`, the origin checks of
`make itest`, `xss.spec.ts` "Disk space shows hostile file names as text".

### A hostile project

A cloned repository or an unpacked archive wants its files deleted, other files
deleted, or its code run.

- A project's text never names a target. The type comes from marker files, the
  targets from Hearth's catalog.
- Git answers five fixed read-only questions, with hooks, filters and file
  monitors off, so a repository's settings start nothing.
- What Git tracks, any `.git`, `.env` files and keys stay. A repository Git
  cannot read is left alone as a whole.
- A rebuild runs the project's tool, and so perhaps its scripts. The page
  shows the exact command and folder and starts it once per click. No
  automation can.

Tests: `TestTrackedFiles` (a repository whose `fsmonitor` is a program),
`TestProjectGit`, `FuzzGitIndex`, `FuzzMarkers`, `TestWhatIsLeftAlone`.

### A program that swaps files while Fusha works

It waits for the preview, then puts a link or another file in the way, or does
so between the check and the move.

- Every step opens the folder with `openat2`, with no links, no way out of the
  home and no other mount, and then works on open folders only.
- Device, inode, creation time and owner must still be those of the preview.
- The move is a rename that replaces nothing. What was moved is looked at
  again; if it is something else, it goes back.
- Deleting a folder never follows a link and never enters another file system.
- The first failure ends the run.

Tests: `TestSwapsAreRefused`, `TestSwapDuringTheMove`,
`TestRacesNeverLeadOutside` (hundreds of thousands of swaps while files are
deleted, held and restored), `TestRemoveChecksWhatItOpened`, and in
`make itest` "a target swapped for a link is refused".

### Hostile names, keep files and catalogs

- Names may hold HTML, line breaks, a leading dash or bytes that are not
  UTF-8. They reach no command line as an option and no page as markup.
- A `.hearth-keep` that cannot be read or understood keeps everything.
- The catalog is part of the binary, so there is none on disk to replace. It is
  checked when it is loaded: every path and every argument must fit a strict
  pattern, and an entry the check does not understand is refused. The list of
  what is never touched holds for its targets too.
- A model's name becomes an argument only if it matches a strict pattern that
  cannot begin with a dash.

Tests: `FuzzParseKeep`, `FuzzGuard`, `FuzzModelFiles`, `FuzzDecode`,
`FuzzErrand`, `TestGuardProperties`.

### A member of group `hearth` who is not the owner's session

They may talk to the root helper directly and want more than its methods give.

- `space.apt_clean` takes one of two words, `space.journal_vacuum` one number
  within limits, `space.coredump_clean` a number of days, `space.scan_mount` a
  mount point that the broker itself sees and a depth, and
  `docker.space.remove` a kind with a full ID or a volume's name. Nothing takes
  a path to delete.
- Bad parameters are refused before polkit is asked, so they cannot be used to
  raise password dialogs either. Good ones need an administrator's password.
- The work that needs root runs in units of its own with one capability each.
  The broker keeps none.
- The scan of the whole disk tells folder names and sizes; other homes are one
  figure.

Tests: `test/pentest/brokerprobe` (over 340 requests to these methods alone),
"refuses a mount only the member sees", `FuzzSpaceParams`,
`FuzzScanMountParams`, `FuzzSpaceRemove`.

### A crash, a full disk or a power cut

Nobody attacks, and files could still be lost.

- The new place of an item is written and synced before it is moved. If that
  fails, it is not moved.
- If the result cannot be stored, the worker's answer stays, and the next start
  records it. Nothing sits in the Trash unknown to the hold area.
- A command that was running when Hearth stopped counts as interrupted.

Tests: `TestWorkStopsWhenItCannotAnswer`, `TestACutShortRunIsRecorded`,
`TestARunThatCannotBeRecorded`, `TestNothingMovesWithoutARecord`.

## What remains

- A program that runs as the owner can empty the Trash, change Hearth's
  database or delete the files itself. Fusha gives it nothing it lacks.
- Between two scans a file can become important. The preview looks again at
  whether it is the same file and in use, not at what it means. That is why
  what does not come back is never chosen beforehand and why the hold exists.
- A rebuild trusts the project as much as running its build by hand does.
- Emptying the Trash and the cleanups as root cannot be undone. They need a
  typed word or an administrator's password, and no automation starts them.
