# Eight features, for a portfolio

## In one paragraph

Hearth is a local-first system manager for one Debian computer. Its newest part
answers one question: if this machine broke now, what could you get back? It keeps
the versions an update replaces, copies the whole system before a large one, stores
encrypted backups and proves them by restoring files every week, and remembers who
changed what in `/etc`. Around that it explains updates, shows what each app may
reach, opens everything you host, and lets an AI program read, and only read, what
it knows. It is written in Go and Svelte 5, runs as the user, and reaches root only
through a closed list of methods.

## Four pictures

All data in them is invented.

![Restore points](../../design/plus/restore.dark.ltr.jpg)
![Why a service does not open](../../design/plus/why.dark.ltr.jpg)
![Backups](../../design/plus/backups.light.ltr.jpg)
![Launcher, in Arabic](../../design/plus/launcher.dark.rtl.jpg)

## The design in six points

1. **Proof, not hope.** A backup counts as proven only after files came back from it
   with the same SHA-256, size and mode, and databases passed their own check. A test
   that did not run is never shown as passed.
2. **The way back works without the thing that broke.** `hearth-rescue` is one static
   program for a text console, with no network and no desktop. The recovery kit is
   plain restic commands. Both are tested on machines without Hearth running.
3. **Root is given IDs, never paths.** Each new root method takes the ID of something
   root stored itself. Wrong ones are refused before a password is asked for.
4. **A cut in the middle is a normal case.** Power is cut in tests during a system
   restore and a backup, and the next start finishes or goes on.
5. **An AI client cannot change anything, by construction.** Its package may not import
   anything that acts, and a test reads the imports.
6. **What a service says is text.** Titles, icons and answers from the network never
   become markup, and a key goes only to the exact address it was saved for.

## Numbers

Measured on the build machine: 4 virtual CPUs, 16 GB of memory.

| What | Result | Limit |
|---|---|---|
| Hearth idle, with everything | 31.0 MB, 0.08% CPU | 40 MB, 1% CPU |
| Hearth with its page open | 35.0 MB, 0.33% CPU at most (Home) | 60 MB, 3% CPU |
| First page load | 305,577 bytes | 307,200 bytes |
| Largest new page | 34,220 bytes (Backups) | 40 KB |
| 200 services in the Launcher | under 300 ms | 300 ms |
| Hostile requests to new root methods | 2,681, none got through | none |
| Reference machines | 4: ext4 with bind mounts, two Btrfs layouts, UEFI with its own /boot | |
