# Eight features: threat model

Who might try what with the features of `docs/specs/plus.md`, what stands in
the way, and the test that shows it. The rules are in
[`SECURITY-INVARIANTS.md`](../SECURITY-INVARIANTS.md). Each phase adds its part.

## By attacker

Who, and where each is stopped. The tables below name the test for each line.

| Who | What they could want | Where it ends |
|---|---|---|
| A hostile web page | Call Hearth from the owner's browser, also by DNS rebinding | `Host` and `Origin` checks and a session key that no page can read; `/mcp` refuses every `Origin` at all ("AI clients"). `/go/` answers the same for any name ("Launcher") |
| A hostile AI client | Change something, read secrets, learn who the owner is | It can only read, by a closed list and a read-only mark that the broker client and the actions obey; masking first, then placeholders; limits and a line in the audit log for each call ("AI clients") |
| Text in logs aimed at an AI | Make the AI of the owner act | Marked as data with a mark the text cannot know. Nothing in Hearth can be changed by the AI; what its own program lets it do is out of reach, and the page says so |
| A member of group `hearth` without root | Use the broker as a way to root | Every method takes IDs from a closed list or that root's store knows. Wrong ones are refused before the password dialog, and so are IDs and previews that are out of date (P-153). `test/pentest/brokerprobe` tries more than 2,600 requests, `internal/broker` tests the order |
| A hostile `.deb` or repository | Run code as root, mislead the owner | Its scripts run as root the moment it is installed; Hearth cannot stop that and does not claim to. Hearth adds no source and accepts no key, installs only what apt itself verified, takes no file from outside, shows a changelog as text ("Updates explained", "Restore points"), and a point from before the update can bring the old versions back |
| A hostile backup server | Read the files, give back others, lose them | Content is encrypted and signed by restic with a password the server never sees. Lost or changed data is found by the weekly tests; a wrong host key is refused ("Backups of files") |
| A stolen backup disk | Read the files on it | Encrypted; the password is not on the disk, and a warning appears if the kit was saved inside the backup. Full restore points on a disk are **not** encrypted: they hold `/etc` and are only for root, so a disk that leaves the house needs LUKS. The setup says so |
| A stolen token | Read or change the machine | Tokens work from this computer only (127.0.0.1). A command's token reads a closed list, a client's token opens `/mcp` only, neither changes anything; both can be revoked at once |
| A hostile service on the network | Script in the page, endless answers, a scan through Hearth | Text only, 64 KiB, a time limit, forbidden addresses checked after the name is resolved ("Launcher") |
| A hostile container label | Add a service, move a key, run markup | A label only suggests, and is text ("Live cards") |
| A hostile dashboard file | A YAML bomb, a link out of its folder, a key that goes elsewhere | Limits before unfolding, `os.OpenRoot`, a preview of all of it ("Live cards") |
| A service that makes Hearth fetch something else, or give away a key | A redirect to the metadata address; a key sent to another host | Every hop is checked like the first; keys go to the address they were entered for and follow no redirect to another host ("Live cards") |
| Link and rename races | Root writes or reads somewhere else | Paths are opened step by step without following links, compared by device and inode, looked at again right before the rename; previews carry a hash ("Config history", "Full restore points", "Shared folders") |
| A full disk | A half-written store, a system that stops | Space is asked for before and looked at while copying: 15% and 1 GB of root stay free. Files are written beside their place and renamed. apt goes on if the hook cannot write ("Restore points") |
| A power cut | A store or a system in between | Units do not depend on hearthd; the journal of a restore is finished from the rescue entry; restic takes up its run. Pulled in the middle by `test/vm/tests/full.sh` and `backups.sh` |

Secrets: `test/itest/secrets.sh` plants a different one in eleven places (a file
in `/etc`, a failed service's log, a package source, an app's override, a
service's address, a live card, an alert channel, a program's arguments, a
backup server, a unit, the journal), has every page, tool, report and command
read, and then searches all that Hearth stores, logs, exports and answers.

## Launcher (S21, S27)

Trusted: the owner at the page or the terminal, and what they typed. Not
trusted: every service, its title, headers, redirects, certificate and size of
answer; name servers; container names and labels; an imported settings file.

| Attempt | What stops it | Test |
|---|---|---|
| Make Hearth fetch a cloud's metadata or Hearth itself, by address, by name, by redirect or as IPv6 | The dialer's list of forbidden addresses, applied to what a name resolves to | `net_test.go`, `FuzzDialer`, `make itest` "the metadata address is never asked" |
| Change a name's address between check and connect | Hearth connects to the address it checked | `net_test.go` |
| Endless body or header, no answer at all | 64 KiB each, a time limit, no keep-alive, 16 checks at once, a host that is off costs two time limits and not forty | `check_test.go`, `launcher.spec.ts` "a hostile one is only slow" |
| Script in a title, name, redirect or helper | Text only, strict CSP, no `{@html}` | `xss.spec.ts` "Launcher service", `launcher.spec.ts` "what a service answers is text" |
| A link that runs something: `javascript:`, `file:`, `ssh://-oProxyCommand=…` | A closed list of schemes and plain hosts, checked three times | `TestLinkURL`, `FuzzValidLink`, `launcher.test.ts` |
| Learn what the owner hosts through `/go/` | It answers with Hearth's page, for any well-formed name | `TestGoAlias` |
| Use a read-only token to list the services | It reaches one route, which needs the short name | `TestReadOnlyTokenOpensServices` |
| Stand in for a service whose certificate was accepted | One fingerprint for one service | `check_test.go` |
| Send the owner's typing to a search engine | None is set; a search needs an engine the owner chose and Enter | `launcher.test.ts` |
| Run or load something through an icon | SVG is rebuilt from a list of allowed parts and shown as an image; other formats become pixels | `icons_test.go`, `launcher-arrange.spec.ts` "a hostile SVG" |
| Fill memory with a small file that unpacks to a huge picture | Its size is read and refused before it is decoded | `TestIconFormats`, `TestBackground`, `FuzzDecodeICO` |
| A page that names an icon on another host | Only its own scheme, host and port; a redirect elsewhere is refused | `TestIconLinks`, `TestLookFindsTheIcon`, `FuzzIconLinks` |
| The icon collection or the weather service answers with something else | Names match a strict pattern before they become a file name; numbers are numbers; places pass the setting's own check | `TestCollection`, `FuzzOutsideAnswers` |
| A key leaves with an exported link | Parts named like a secret are dropped | `launcherExport.test.ts`, `launcher-arrange.spec.ts` "the exported page" |
| A name breaks out of the exported page | Everything is escaped, and the page's own policy forbids scripts | `launcherExport.test.ts` |
| A screenshot of the demo view gives something away | It is built from invented names; tests look through text and attributes | `launcherExport.test.ts`, `launcher-arrange.spec.ts` "look" |

## Live cards, finding and importing (S28)

Not trusted: an app's answer, labels, imported files, a dashboard's folder.
Worth stealing: the keys.

| Attempt | What stops it | Test |
|---|---|---|
| Get a key sent to another host, by a redirect or by changing the service's address | A key is tied to scheme, host and port; redirects are not followed with it; a new address needs a click | `card_test.go`, `launcher-cards.spec.ts` "a key does not follow" |
| Read a key from the API, a log, the audit log, a preview, an export or a database copy | None of them gets the value; the file is 0600 | `make itest` "the key is in no answer", `TestImportApply` |
| An app repeats the key in its answer or error | The value is masked in the answer the page may browse; reasons are codes, not the app's text | `card_test.go`, `launcher-cards.spec.ts` "a custom card" |
| Use the custom card to change something in an app | GET only | `card_test.go` |
| Use the port search to scan a network | One private host per request, a fixed list, a pause, refused outside home ranges | `TestPorts`, `make itest` "only home addresses" |
| A YAML bomb, a deep or endless file | Limits before unfolding | `TestYAMLLimits`, `FuzzImport`, `make itest` |
| A dashboard's folder links to another file | `os.OpenRoot` | `TestImportApply` |
| A container's label adds or changes a service, or carries a key into Hearth | A label only suggests; other label names are dropped while decoding | `TestLabels`, `make itest-docker` |
| Hostile names, titles and answers | Text everywhere | `launcher-cards.spec.ts` |

## Config history (S29)

Not trusted: what stands in `/etc`, names of files, etckeeper's commits,
output of checkers, a downloaded package, hearthd and the browser. Worth
stealing: passwords and keys in `/etc`. Worth misusing: a writer that is root.

| Attempt | What stops it | Test |
|---|---|---|
| Read a password or key from the store, the API or the page | Not stored by name, by mode or by what is in it; the rest is masked line by line | `make itest` "Secrets", `FuzzMaskLine`, `FuzzHoldsSecret` |
| Guess a secret from its hash | No hash is recorded for content that is not kept | `confhist_test.go` |
| Find out by searching whether a text stands in a masked line | A search sees the masked line | `make itest` "a search does not find it" |
| Make undo write a chosen path or content | IDs only, looked up in root's own store | `make itest` "an undo with a path is refused", `etchist_test.go` |
| Swap the file or a folder for a link between preview and write | Opened without following links below `/etc`, compared again right before the rename, hash of the preview | `confhist_test.go` "no link followed", "refuse changed" |
| Lock the owner out with an old, broken sudoers, or keep the machine from starting with an old fstab | The checker sees the result first; sudoers is strict | `make itest` "broken sudoers" |
| Bring back an old password by undoing shadow | Refused, content not kept | `confhist_test.go` |
| Reach root's mounts or capabilities through a checker's configuration | The check unit has a mount namespace of its own, no network, and drops CAP_SYS_ADMIN before a program runs | `check.go`, `make itest` "left no mount behind" |
| A false package default | apt verifies what it downloads; the comparison only shows | `make itest` "the package's own version" |
| Fill the disk | 200 MB, 90 days, then one a week for a year | `confhist_test.go` |
| Hostile names, lines, commits, output | Text everywhere | `confhist.spec.ts` |

## Updates explained (S30)

Not trusted: what sources, changelogs, packages and logs say, apt's settings of
other programs, hearthd and the browser as seen by the broker. Worth misusing:
a repair that runs as root, and trust in what the page advises.

| Attempt | What stops it | Test |
|---|---|---|
| Markup or a link in a changelog, a source's name, an error or a log | Plain text everywhere, no address becomes a link | `updates.spec.ts`, `make itest` "HTML in a changelog stays text" |
| Turn the reader into a way to fetch or read something chosen | Only packages of the last look; version and source are apt's, the name is validated | `make itest` "a package that is not waiting", "so is a path" |
| Change the system by looking at it | Simulations only; the check has its own folder and clears apt's hooks | `make itest` "lists and cache were not touched" |
| Start the repair for nothing, or in the middle of another program's work | dpkg's state and its lock are looked at by the broker | `make itest` "with nothing to repair", "another program" |
| Pass the repair or the log method something | They take no parameter | `updates_test.go`, `make itest` |
| Have root read another file through the log's name | Opened without following links, regular files only | `updates_test.go` in `internal/broker` |
| Show a password that stands in a source's address | Removed when the source is read; apt's messages are cleaned too | `parse_test.go` |
| Make the parser fail or hang | Bounded input, lines and counts; low priority, memory limit, end time | `FuzzAnswers`, `FuzzSources`, `FuzzChangelog` |
| A changelog that unpacks without end | 2 MB are read, no more | `notes_test.go` |
| Lead the owner to mix releases or trust a changed key | The texts advise against it, and Hearth edits no source | texts in `updates.en.json` |

## Restore points (S31)

Not trusted: hearthd and the browser as seen by the broker, whatever a saved
file became on the disk, the network, names and logs of packages. Worth
misusing: a way to install a chosen or old, vulnerable package as root, and a
hook that runs as root in every apt run.

| Attempt | What stops it | Test |
|---|---|---|
| Have root install a package of the attacker's | No method takes a file, a path or a version; files come from apt or from what is installed | `make itest` "refused: restore.create", `TestRequestsRefused` |
| Plant a file in apt's cache | Taken only if root alone could write it, and only if it says it is the installed version | `TestTakeChecksFields` |
| Change a saved file and wait for a rollback | SHA-256 is computed again before use | `make itest` "a package file changed after it was saved is refused" |
| Go back to an old version with a known hole | The password each time; the preview shows both versions; automations are refused | `make itest` "without the administrator nothing goes back", `spec_test.go` |
| Show one plan and carry out another | The plan's hash, made again by the unit | `make itest` "a plan from before is not carried out" |
| Break the system by taking back its core | Refused by source package, whatever is chosen | `make itest` "choosing the core package changes nothing" |
| Use the hook to stop or slow down apt | Time limit, always succeeds, reads all of apt's text | `make itest` "a hook that crashes", "hangs", "reads only a little", "a full disk", "is gone", "a busy store" |
| Feed the hook a crafted text | Names are validated and must be installed; bounded size | `FuzzHook`, `TestHook` |
| Fill the disk, or push good points out | The last 15% stay free; twelve a day; pinned and last healthy points stay | `TestMakeSpaceAndTime`, `TestKeepPinDelete`, `TestMethods` |
| Have another file saved under a harmless file's owner and mode | The file that is read must be the one that was looked at | `TestSaveNoSwappedFile` |
| Read other people's files through a saved package | The store is root's, and no method returns content | `make itest` "the store is root's alone", "no saved file can be read by others" |
| Secrets or markup in the log of a failed service | Masked in the unit, shown as text | `make itest` "with the lines of its log, secrets masked", `restore.spec.ts` |
| A cut in the middle of a rollback | The unit does not depend on hearthd; dpkg's state is offered for repair (S30); the point stays | `updates.sh` "interrupted" |

## Full restore points and hearth-rescue (S32)

Not trusted: hearthd and the browser as seen by the broker, names of files and
packages, a disk that was used elsewhere. Worth misusing: a unit that writes
the whole system as root, and a copy of every setuid program.

| Attempt | What stops it | Test |
|---|---|---|
| Send a path or a device to copy or to restore from | IDs only, checked for their form before the password is asked and then looked up in the broker's own list | `TestBroker`, `make itest` "refused: restore.full" |
| Start a setuid program with an old hole out of a point | The folder is 0700 root; one that others can enter is refused | `fullpoint_test.go` |
| Change a file of a point and wait | SHA-256 of each file before it is used | `fullpoint_test.go` |
| Swap a folder for a link while files are read or written | Each folder is opened without following links and files are named through it; rights go to the file that was opened | `safe_test.go` in `internal/fullpoint` |
| Leave a machine that does not start | A kernel must have its modules; the journal of the restore; the entry in the boot menu | `test/vm/tests/full.sh`, power cut in the last stage |
| Fill the root disk | Another disk is preferred; 15% and 1 GB stay free, looked at while copying | `fullpoint_test.go`, `full.sh` "root did not fill up" on L1 |
| Destroy a container's data | Data folders are found from Docker's settings and left out of points and restores | `full.sh` "has its data, of before and of afterwards" |
| Go back behind the owner's back | Password each time, typed word, no automation | `full_test.go`, `spec_test.go` |
| Mislead at the console with a name | Control characters and everything beyond ASCII are replaced | `TestPlain`, `TestList` |
| Use the rescue entry at the keyboard | Accepted: it only goes back to points that exist, and GRUB's editor already gives a root shell; a GRUB password covers both | |

## Backups of files (S33)

Not trusted: names in home, the target's server and what it says, other users
of the machine, a page in the browser. Worth stealing: the password that opens
everything, and the keys of a cloud. Worth destroying: the old runs.

| Attempt | What stops it | Test |
|---|---|---|
| Read the password from the process list | It goes through the environment, which only the same user can read | `make itest` "not in any argument" |
| Find it in a log, the audit log, the database or an export | It is in a file of its own; its type prints nothing; restic's messages are matched to codes and cut | `make itest` "not in a log", "the export holds no password"; `filebackup_test.go` |
| Have the keys sent to another server | They are kept with the target they belong to; a changed target needs them again | `TestPasswordAndKeys` |
| Turn a folder, host or bucket into an option | Values are validated and passed after `--` or in the environment | `FuzzTarget`, `FuzzPatterns`, `safeexec` tests |
| Encrypt home and wait until old runs are gone | A run with far more changes than usual stops all deleting and says so on Home; monthly runs stay for a year | `make itest` "half of the files gone" |
| Encrypt home slowly, or with the user's rights delete the repository too | Not stopped: the program has the user's rights. A disk that is unplugged, or a server that only takes new data (`rest-server --append-only`), helps | |
| Pretend to be the SFTP server | ssh's known hosts, never accepted by itself | `make itest` "not trusted" |
| A backup that would die with its disk | Physical disks are compared, not paths | `test/vm/tests/backups.sh` for partitions, LUKS and bind mounts |
| Write into the empty folder of an unmounted disk | The target must hold the repository; a new one is only made by the setup | `test/vm/tests/backups.sh` |
| Bind the target into the folder that is backed up, so that a run stores itself | Mounts below the folder are compared with the target too | `TestInsideByMount`, `test/vm/tests/backups.sh` |
| A disk that was pulled out and does not open any more | Its own message with the way out, and an alert at once; not "waiting for its disk" | `TestDiskThatDoesNotOpen`, `test/vm/tests/backups.sh` |
| Pull the plug in the middle | restic stores data before it refers to it; the next run removes the stale lock and goes on | `test/vm/tests/backups.sh`, `make itest` "cut off in the middle" |
| Markup in a path, a disk's label or a server's answer | Shown as text | `backups.spec.ts` |
| Rot at the target that nobody notices | Structure each week, the data slice by slice, a real restore each week; a failure is urgent | `make itest` "a flipped byte", "a missing pack file", "a wrong password" |
| Call a test passed that never ran | "Did not run" is a result of its own and clears no alert | `make itest`, `internal/filebackup` tests |
| Make a restore write outside its folder, or over files | Restored beside the target first; in place needs the typed word and the old file goes to the Trash | `internal/filebackup` restore tests |
| Run markup or script from a stored file when it is looked at | Text as text; pictures by their first bytes, from a `data:` address | `backups-restore.spec.ts` |

## The system's own backup (S33)

Worth stealing: its password, since the archives hold the apps' secrets. The
page and hearthd run as the user, so neither is trusted with it.

| Attempt | What stops it | Test |
|---|---|---|
| Have root write somewhere | A target from a closed list; a disk by UUID, a fixed folder, no links, mounts only where removable disks go | `make itest` "refused", `sysbackup_test.go` |
| Have root send the archives to another server | Setting a target asks for the administrator's password and makes a new repository password | `make itest` "without the administrator's yes" |
| Read the password or keys | Root's file, 0600; restic gets them in its environment, which other users cannot read; the status names neither | `make itest`, "secrets" |
| Bring back an old or forged archive over a good one | A restore only adds what is missing, owned by root, 0600; the app's own restore checks the archive again | `make itest` "never replaced" |
| Use the unit as a way to root | Fixed command, no arguments from outside, no home, few capabilities, a request file only the broker writes | `make itest` exposure level |

## App permissions (S34)

| Attempt | What stops it | Test |
|---|---|---|
| Give an app more than the user sees | A way out of the sandbox is asked about by its rule; every change is listed | `make itest` "a way out of the sandbox is asked about", `flatperm.spec.ts` |
| Write another file through the override | Only `flatpak/overrides/<app>` with a checked ID, no link followed, no path from the browser | `make itest` "a link is never written through", `service_test.go` |
| Put a line of its own into the override | Kinds, keys and modes from closed lists or as Flatpak allows; a value with a line break is refused | `FuzzEdit`, `rights_test.go` |
| Lose what the user or Flatseal wrote | Compare before writing, unknown lines kept, undo to the exact bytes | `make itest` "undo brings back the exact file" |
| Look harmless with a clever right | Paths are resolved, the closest folder counts, wildcards on the bus are covered, unknown rights are shown | `rights_test.go`, `make itest` |
| Get more with a quiet update | The app's own rights are compared after each change of Flatpak | `make itest` "an update that adds rights" |
| Run markup from an app's name or ID | Text only | `flatperm.spec.ts` |
| Read secrets from an override's variables | Variables are not in the answer of the API | `service_test.go` |

## Shared folders and Tailscale (S35)

| Attempt | What stops it | Test |
|---|---|---|
| Share more than the user meant, through a link, `..` or a bind mount | The folder is resolved and compared by device and inode; whole home, system and hidden folders refused | `make itest` "refused", `samba_test.go` |
| Share keys by accident | The folder is searched first, and refused if that takes too long | `make itest` "refused: … (keys)" |
| Let everybody in | The list of accounts and `guest_ok=n` go with every share | `make itest` "without a password it is refused" |
| Read the Samba password | Standard input only; masked in the audit record | `make itest` "the password is in no log", "nor in anything Hearth stored" |
| Set the password of another account, or join one to the group | The methods take no name; the broker uses the caller's | `internal/broker/samba_test.go` |
| Open the machine to the internet through the firewall | Only a local network is offered, in a question of its own | `make itest` "for one network", `shares.spec.ts` |
| Run markup from a share, a machine or a device name | Text only | `shares.spec.ts` "hostile names are text" |
| Change the private network through Hearth | There is no request that changes anything | `internal/tailnet` tests, `shares.spec.ts` "nothing is changed" |
| Hide a public address behind a new form of the answer | What cannot be read is "unknown" in Security, not "nothing" | `tailnet_test.go` |

## AI clients (S36)

| Attempt | What stops it | Test |
|---|---|---|
| Change something through a tool | No such tool; one reading function; the read-only mark in the broker client and the actions | `internal/mcp` `TestImports`, `cmd/hearthd` `TestMCPOnlyReads`, `make itest` "and none changed a thing" |
| Call it from a web page, or by DNS rebinding | Any `Origin` or `Sec-Fetch-Site` and any other `Host` is refused | `make itest` "a web page of another origin is refused", `ai.spec.ts` |
| Reach it from the network or a container | Loopback only | `make itest` "still only on loopback", "a container's own network cannot reach it" |
| Use a client's token for the rest of Hearth, or a session for `/mcp` | Each opens one thing only | `make itest` "the token opens nothing else" |
| Find a token | 0600 files, never in an argument, address, log or other program's settings | `make itest` "its token is in a file of the user" |
| Give the AI orders through a log line | Marked as data with a mark the text cannot know; nothing here can be changed by the AI. What the client's other tools do is beyond Hearth, and the page says so | `make itest` "a planted order comes marked as data" |
| Get secrets out | Masked before anything else | `make itest` "planted secrets are masked", `FuzzText`, `FuzzHide` |
| Learn who the user is | Placeholders; exceptions only for a model on this computer | `TestPrivacy`, `make itest` "and the user's name and mail address" |
| Keep the machine busy | Limits for each client, and for all together | `TestWhoMayCall` |
| Read without a trace | No answer without its line in the audit log | `internal/mcp` tests |
| Run markup from a client's name or arguments | Text only | `ai.spec.ts` "hostile names are text" |
