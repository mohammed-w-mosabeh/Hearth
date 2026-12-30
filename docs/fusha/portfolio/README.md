# Fusha, for a portfolio

## In one paragraph

Fusha is the disk space module of Hearth, a local-first system manager for
Debian. It scans a home of 400,000 files in under a second, recognises
what fills it (build output, tool caches, AI models, Docker, system
leftovers), says what would happen if each thing went, and cleans up through a
plan the user reviews first. What it removes is held in the desktop's Trash and
can be put back. It is written in Go and Svelte 5, runs as the user, and reaches
root only through a small helper with a closed list of methods.

## Three pictures

All data in them is invented.

![Overview](../../design/fusha/overview.dark.ltr.jpg)
![Review](../../design/fusha/review.dark.ltr.jpg)
![Map, in Arabic](../../design/fusha/map.light.rtl.jpg)

A cleanup from scan to restore, as a film:
[`cleanup.gif`](../../design/fusha/cleanup.gif).

## The safety design in five points

1. **The browser never sends a path.** It names findings of the last scan, then
   a stored plan. A one-time token is bound to a hash of every step.
2. **What was reviewed is what goes.** Right before each step the target is
   opened without following links and must still have the same device, inode,
   creation time and owner. A swapped file is refused; one swapped during the
   move goes back.
3. **Nothing vanishes at once.** Items are renamed into the Trash of their own
   disk after their new place is written down, so a crash or a full disk loses
   nothing. Restoring never overwrites.
4. **Doubt keeps.** What Git tracks, keys, browser profiles, files in use and
   anything a rule cannot read are left alone. No rule or automation can delete
   for good.
5. **Root is a short list.** Three cleanups with a word or a number as their only
   parameter, checked before the password dialog, each in a sandboxed unit.

## Numbers

Measured on the build machine: 4 virtual CPUs, 16 GB of memory.

| What | Result | Limit |
|---|---|---|
| Scan of 400,000 files | 0.6 s, 36 MB | 20 s, 200 MB |
| Scan of 1,000,000 files | 1.8 s, 50 MB | 300 MB |
| Difference from `du` | none, to the byte | 1% |
| Hearth idle, with Fusha | 37.8 MB, 0.05% CPU | 40 MB, 1% CPU |
| First page load | 300,707 bytes | 307,200 bytes |
| Coverage of plan, hold and protected paths | 93%, 92% and 98% | 90% |
| Swaps during deletes in the race test | over 600,000, none led outside | none |
