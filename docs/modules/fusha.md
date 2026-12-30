# Fusha: free up space safely

[العربية](fusha.ar.md)

Fusha (Arabic فُسحة, "room to breathe") is Hearth's **Disk space** page. It
shows what fills the disk, says what would happen if each thing went, and
moves what you choose to a place you can still get it back from.

![Disk space, overview](../design/fusha/overview.dark.ltr.jpg)

Open it from the sidebar, with `g` then `v`, or from Ctrl+K.

## Clean up in four steps

1. **Scan.** Press **Scan**. Your home is read as you, at low priority. A home
   with 400,000 files takes a few seconds.
2. **Choose.** Each tab lists what it found. Things that rebuild by
   themselves in places you no longer work in are ticked already. Nothing
   that holds your own data ever is.
3. **Review.** Press **Review** (or `r`). You see every step, in order: what
   is freed now, what is freed when the hold ends, which command runs, and
   what was refused and why. What cannot be undone asks you to type a word.
4. **Clean up.** The first failure stops the run. The result, and everything
   that is held, is on the **Held items** tab.

To take something back, open **Held items** and press **Restore**. If its old
place is taken, it gets a free name beside it. Held items also lie in the
desktop's own Trash. They are deleted after three days; you can change that in
**Settings**.

## What the colours mean

| Label | What happens if it goes |
|---|---|
| **Rebuilds** | It comes back by itself or with one command, without a download |
| **Downloads again** | It comes back over the network. Hidden on a metered connection until you ask |
| **Kept, then gone** | Your own file. It is held first, then deleted |
| **Gone for good** | Nothing brings it back. It needs a typed word |

## The tabs

| Tab | What it shows |
|---|---|
| **Overview** | Each disk, what would come back, when it is full at the current pace, and the space no folder explains |
| **Map** | Your home as rings or boxes. Click a folder, or use the arrows and Enter |
| **Projects** | Projects and their build output (`node_modules`, `target`, `.venv` and others), with Git state and last activity |
| **Caches** | What developer tools, editors, browsers and AI tools keep, models one by one |
| **Large files** | Large files and old installers. Never ticked for you |
| **System and Docker** | apt's downloads, the journal, crash dumps, old Trash, unused Flatpak and snap versions; Docker's images, containers, volumes, logs and build cache |
| **Ghost space** | Files that were deleted while a program still holds them. Restart the program to get the space back |
| **Growth** | Which kind of thing grew this week, with what was installed at the time |
| **Held items** | What can still be restored, and past runs |
| **Settings** | Days to hold, when a project counts as idle, limits, folders to skip |

**Details** beside anything Fusha found opens a drawer with its full path, its size to the byte, why it is listed and how it comes back.

![Review before anything goes](../design/fusha/review.dark.ltr.jpg)

## Projects

- A project is **idle** after 14 days without activity. Only then, and only
  if Git says everything is committed, is its build output ticked.
- The **pin** keeps a project out of every list. A file named `.hearth-keep`
  in the project does the same for everyone who has the repository. An empty
  file keeps all of it; lines name single folders.
- **Rebuild** shows the exact command first. It runs as you and can run the
  project's install scripts, as it would in a terminal.
- What Git tracks is never offered.

## Docker

- Images, stopped containers and build cache count as unused after 30 days.
- A volume that somebody named may be all there is of a database. It goes only
  by itself, and you type its name.
- What belongs to an app made in Hearth is shown and refused here; use its own
  page.
- A container's log cannot be cut safely from outside. Hearth links to the
  container. For its own apps, set `log_max_mb`.

## When the disk is almost full

Under 5% free, the page opens with the quickest gains. They skip the hold, as
moving things to the Trash frees nothing, and so only things that come back are
among them.

## By itself

- A disk alert says how much would come back and links to the review.
- An automation can **prepare a cleanup**: it scans and notifies you.
- An automation can **hold what rebuilds** in idle projects. It waits for your
  approval unless you allow it in Settings. No automation deletes for good.

## In a terminal

```sh
hearth space                     # each disk and what would come back
hearth space scan                # look at your home, without hearthd
hearth space scan --root ~/code  # one folder
hearth space --json
```

These only read.

## What it never touches

Your home and Documents as a whole, keys and password stores, browser
profiles, `.git`, `.env` and key files, anything Git tracks, other people's
files, other disks mounted below a folder, whatever a program has open, and
Hearth's own data. The full rules are S16m to S16t in
[`SECURITY-INVARIANTS.md`](../SECURITY-INVARIANTS.md), and who might try to get
around them is in [`THREATS.md`](../fusha/THREATS.md).

## Questions

**I cleaned up and the disk is as full as before.** What is held still takes
its space until the hold ends. On Btrfs, a snapshot can keep it too; the review
says so.

**The disk is fuller than all folders together.** Scan the whole disk on
**Overview**. It asks for an administrator's password, because it reads other
folders' sizes. The bar then shows deleted files, reserved blocks and the rest.

**It says "it changed since the preview".** The file is not the one you were shown,
so it was left alone. Scan again.

**A cache is not offered.** Its program may be running, or you pinned it with
**Keep**. Both are shown on its row.
