# Recovery: what you could get back

[العربية](recovery.ar.md)

Three pages answer one question: **if this machine broke now, what could you get
back?** The answer stands on Home and on top of each of them.

| Page | Brings back |
|---|---|
| **Restore points** | The system: packages, their versions, settings |
| **Backups** | Your files, also on another machine |
| **Config history** | One settings file, or one change |

![Restore points](../design/plus/restore.dark.ltr.jpg)

## The first hour

1. Open **Backups**, set one up, save its recovery kit and let it run.
2. Open **Restore points**, read the check for full points and make the first.
3. Print the **rescue card** and keep it beside the machine.

## Restore points

**A light point** is made before each update from Hearth. Agree once on the page
and it is also made for apt in a terminal. It keeps the exact versions that the
update replaces and removes. Whatever could not be kept is named before you start.

After the update Hearth looks at what ran before. If two services stopped, Home
says so with their names, their last log lines and a **Roll back** button.
Nothing goes back by itself.

Rolling back shows first what goes back, what is removed and what stays. The core
of the system (libc6, dpkg, apt, systemd, kernels, boot loaders) always stays;
databases stay unless you tick them, as an old version may not read new data.

**A full point** is the whole system without your files: a snapshot on Btrfs, or
a copy on the Linux disk with the most room that is not the system's. Your home,
containers' data and databases are not in it, and going back does not touch them.
Turn it on after reading the check, which says where, how large, what is left
out and what the risks are. Not possible on ZFS, with systemd-boot, or with only
an NTFS or FAT disk to store it on.

### When the system does not start

Turn the machine on, open the boot menu and choose **Hearth rescue**. On this
computer's own rescue card you find the keys to press. `hearth-rescue` needs no
network, desktop or Hearth:

```sh
sudo hearth-rescue               # a menu
sudo hearth-rescue list          # the points
sudo hearth-rescue show 1        # what going back would do
sudo hearth-rescue restore 1     # go back; it asks for YES
sudo hearth-rescue finish        # finish a restore that was cut off
sudo hearth-rescue config        # undo a change in /etc
sudo hearth-rescue kernel        # start the kernel from before, once
```

If the machine changed since you printed the card, the page says so.

## Backups

One page sets one up. The defaults fit most people: your home, every day, 7
daily, 4 weekly and 12 monthly runs. Caches, virtual machines and what can be
built or downloaded again are left out; the page shows how much that saves.

**Where to**: another disk, a disk that you plug in (also NTFS), SFTP, S3,
Backblaze B2, a restic server or a cloud through rclone. A red warning says when
your files and their backup would be on the same physical disk.

**The recovery kit** has the place, the password and the plain commands that
bring your files back on a machine without Hearth. The first run waits until you
have saved it and typed back the end of the password. **Without the password
nobody can open the backup, not even Hearth.** Keep the kit somewhere else than on
this computer.

**Last proven restore** is the headline, not the last run. Every week Hearth
restores a few files for real and compares them, checks the structure, and reads
another slice of the stored data. A failed test is urgent and names the file. A
test that did not run is never shown as passed. **Rehearse a full restore** brings back
everything to a folder of your choice and says how long it took.

If a run changed far more files than usual, no old run is deleted until you have
looked. It may be a big tidy-up, a mistake or ransomware.

**Bringing files back**: open a run like a folder, or search in all runs. They go
to a new folder. To put them back in place you type a word, and what they replace
goes to the Trash first.

**The system's own backup** is a second one for what your account cannot read:
archives of your apps, the config history and the package lists. It has a password
and a kit of its own.

## Config history

Every change in `/etc` with who made it: a package, Hearth, or somebody by hand.
Compare any two dates, or with the package's own file. **When did this line
appear?** searches all of it.

**Undo** shows the exact result, lets the program that reads the file check it
(such as `sshd` or `visudo`), and then writes. It offers to reload the service and
never does so alone. An undo can be undone.

Files that hold secrets are listed without their content. Lines that may hold one
are masked and say so.

## In a terminal

```sh
hearth restore      # points
hearth backups      # runs and tests
hearth config       # changes in /etc
```

These only read.

## Questions

**Are my photos in a restore point?** No. Points are for the system; backups are
for files.

**Does a restore point need a second disk?** A light one does not. A full one
stands on another Linux disk or partition, or is a Btrfs snapshot. A snapshot on
the same disk does not help when the disk breaks; a backup does.

**I removed Hearth. Are my points gone?** `apt purge` keeps them, app backups and
the config history, and says where they are.
