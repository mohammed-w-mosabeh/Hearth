# Updates explained, and what your apps may do

[العربية](updates-and-permissions.ar.md)

## Updates

The page **Updates** answers two questions: why did an update not arrive, and
what will this one bring?

![Updates](../design/plus/updates.dark.ltr.jpg)

**Why a package is not at its newest version.** One main reason in plain words,
what it was read from, and what to do: you hold it, a pin (with file and line),
it needs packages added or removed, another package blocks it (the chain, one step
per line), it is released in steps, or no source has it any more. Hearth never
suggests mixing Debian releases to get a newer version.

**Why no updates arrive at all.** A source that does not answer or whose key is
missing, with file and line; lists that are old; no security source (red); more
than one release; automatic updates that are off or failed; downloads held back
on a metered network; an interrupted dpkg, with a repair.

**What an update brings.** Old and new version, size, whether it is for security,
which services it restarts, whether a reboot is needed. **What's new** shows only
the changelog entries newer than what you have, with CVE numbers marked.

**The update itself** fetches the lists, shows what will change, makes a
[restore point](recovery.md), downloads, installs, and then looks whether
everything still works. It asks for the password once. If the download fails,
nothing has changed.

## App permissions

The page **App permissions** says what each Flatpak app can really reach.

![App permissions](../design/plus/permissions.dark.ltr.jpg)

| Line | Meaning |
|---|---|
| **Well contained** | It sees its own files and what you hand it |
| **Contained, with exceptions** | It may do something more, which is named |
| **Can read all your files** | Your whole home is open to it |
| **Not really sandboxed** | It has a way out, so it can do what you can |

It counts side doors too. "All devices" includes the camera. The sound connection
includes the microphone. An app on X11 can see other windows and keys.

**Who can reach what** turns it around: pick the camera, the microphone, your
files, SSH keys, location or the network, and see every app that can.

**Switches** change a right for you only, without a password. Each says what may
stop working. The app has to be restarted; Hearth offers it and never does it
alone. Every change is listed and **Undo** brings back the exact file. What
Flatseal or you wrote by hand is kept.

When an update gives an app a new right, you get a notification with the
difference.

Programs that are not Flatpaks can reach everything you can. Nothing on this page
changes that.

## In a terminal

```sh
hearth updates
hearth permissions
```

These only read.
