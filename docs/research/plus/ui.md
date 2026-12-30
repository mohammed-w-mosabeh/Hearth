# How others show the same jobs

Written 2026-12-23. *Read* means the linked page, or a search extract of it, was used for the idea. The weaknesses are this project's own judgement, except the two with a source: Timeshift's own sentence about Docker and KDE's bug. The rows without a link come from general knowledge of the program and nothing in the plan rests on them.

| Program | Idea to take | Weakness to avoid |
|---|---|---|
| [Timeshift](https://github.com/linuxmint/timeshift/blob/HEAD/README.md) (*read*) | A wizard that ends in a plain table of points | Says only in its README that Docker is not supported |
| [snapper, Btrfs Assistant](https://github.com/openSUSE/snapper/blob/HEAD/README.md) (*read*) | A point before and after each package run, made without asking | Rollback silently depends on the subvolume layout |
| Windows System Restore | "Scan for affected programs" before restoring | Turned off or empty when it is needed, without telling anyone |
| macOS Time Machine | One switch, and browsing by date | Says "last backup", never "last tested restore" |
| [Backrest](https://github.com/garethgeorge/backrest/blob/HEAD/README.md) (*read*) | Shows that it is only restic underneath | Speaks restic's language: repos, plans, prune |
| [Zerobyte](https://github.com/nicotsx/zerobyte/blob/HEAD/README.md) (*read*) | Restore from the page, down to one file | Needs Docker, and extra rights for remote folders |
| [Vorta](https://github.com/borgbase/vorta/blob/HEAD/README.md) (*read*) | Clear list of runs | Checks are a hidden tab |
| [Pika Backup, Deja Dup](https://github.com/pika-backup/pika-backup/blob/HEAD/README.md) (*read*) | Very few choices; opens a run in the file manager | Little to see when something fails |
| [Duplicati](https://github.com/duplicati/duplicati/blob/HEAD/README.md) (*read*) | Guided target setup with a test button | Local database that can need repair |
| [Flatseal](https://github.com/tchx84/Flatseal/blob/HEAD/README.md) (*read*) | Every right, with a mark for changed ones | Technical words; does not say that "all devices" includes the camera |
| [KDE's permission page](https://bugs.kde.org/show_bug.cgi?id=499823) (*read*) | In the system settings, where people look | Audio was labelled wrongly at first (KDE bug 499823) |
| Android's permission manager | Turned around: pick the camera, see the apps | Hides rights that cannot be changed |
| etckeeper with a git page | Who changed what, and when | Knows no owners or modes, and may store secrets |
| Cockpit, updates and shares (*read*) | Updates with their severity in one list | Shares need a plugin from another maker |
| Tailscale's own app | Copy the address with one click | On Linux mostly a command |
| [Red Hat's linux-mcp-server](https://github.com/rhel-lightspeed/linux-mcp-server/blob/HEAD/README.md) (*read*) | Fixed, read-only tools; log files from a list | A read and write mode exists behind a setting |
| [LM Studio's MCP screen](https://lmstudio.ai/docs/app/mcp) (*read*) | Asks before each tool call | A JSON file to edit by hand |
| [Homepage](https://github.com/gethomepage/homepage/blob/HEAD/README.md) (*read*) | Status and numbers on the tile, container labels | YAML only, no editor in the browser |
| [Homarr 2](https://homarr.dev/docs/) (*read*) | Arrange everything in the browser | A database of its own, with accounts |
| [Dashy](https://github.com/Lissy93/dashy/blob/HEAD/README.md) (*read*) | Search first, hotkeys, aliases | Hundreds of options |
| [Heimdall](https://github.com/linuxserver/Heimdall/blob/2.x/readme.md) (*read*) | Knows the app from its name; Ctrl+K opens a quick launcher on any page | Few live numbers |
| [Glance](https://github.com/glanceapp/glance/blob/HEAD/README.md) (*read*) | One program, helpers grouped under their app | Configuration files only |
| [Homer](https://github.com/bastienwirtz/homer/blob/HEAD/README.md), [Flame](https://github.com/pawelmalak/flame/blob/HEAD/README.md), [Organizr](https://github.com/causefx/Organizr/blob/HEAD/README.md) (*read*) | Homer: one static page, works offline | Homer and Flame do not say why something is down; Organizr puts apps in frames, which many refuse |

What none of the dashboards does, and what this Launcher is for: say in one sentence why an app does not open, and offer the fix.

A search for Arabic guides to these dashboards found none, so the Arabic wording has no established terms to follow. Names: **المنصّة** was considered and dropped, because it also means "platform"; the page is called **بوابة التطبيقات**, "the gate to the apps". Restore point is **نقطة استعادة**, backup **نسخة احتياطية**, config history **سجل الإعدادات**, recovery **الاستعادة**.
