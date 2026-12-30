# Eight features: audit against the spec

Every item of section C of `docs/specs/plus.md`, with where it is, what proves it
and how to reach it. DONE means built, reachable by clicking or in a terminal, and
tested. "Decided" means built differently from the text, with the reason in
`DECISIONS.md` under that number. Nothing is PARTIAL, STUB or MISSING.

Short names: `I/` is `internal/`, `W/` is `web/src/`. "itest `x`" is
`test/itest/x.sh`, which uses the built package in a Debian 13 container. "vm `x`"
is `test/vm/tests/x.sh` on a virtual machine. "e2e `x`" is
`test/e2e/tests/x.spec.ts`, in a browser. Names that start with `Test` or `Fuzz`
are Go tests in the folder named under "Where".

What only a virtual machine proves is in `FINAL_REPORT.md`.

## C1. Config history

Reach it: **Config history** in the menu, group Recovery (`#/config`).

| Item | Status | Where | Proof |
|---|---|---|---|
| Root's own store, content-addressed, with owner, mode, ACLs and attributes | DONE | `I/confhist/store.go`, `entry.go` | `TestTakeStoresOnlyChanges`, `TestUndo`, `FuzzACL`; itest `check` |
| etckeeper's commits in the same timeline | DONE | `I/etchist`, `W/routes/ConfigHistory.svelte` | `TestTimelineNamesHearth`; e2e `confhist` |
| Hourly, around packages and before Hearth's own writes | DONE, decided (P-055, P-075) | `packaging/`, `I/confhist/take.go` | `TestUnits`; itest `check` "config history" |
| 90 days, then weekly for a year, 200 MB at most | DONE | `I/confhist/prune.go` | `TestPrune` |
| Secrets are never stored, only that they changed | DONE, decided (P-048) | `I/confhist/secrets.go` | `TestNothingSecretInStore`, `FuzzHoldsSecret`; itest `secrets` |
| Masked lines are marked | DONE, decided (P-047, P-049) | `I/confhist/secrets.go` | `TestMaskedLines`, `FuzzMaskLine` |
| Grouped by cause | DONE, decided (P-050) | `I/confhist/cause.go`, `session.go` | `TestCauses`, `TestHandAfterPackage`, `FuzzSessions` |
| Diffs, any two dates, the package's default | DONE, decided (P-052) | `I/confhist/view.go`, `W/components/confhist/FilePanel.svelte` | itest `check` "config history"; e2e `confhist` |
| "Your changes to this system" and waiting merges | DONE | `I/confhist/mine.go` | `TestMineAndMerges`, `FuzzReadConffiles`, `FuzzWaiting` |
| "When did this line appear?" | DONE | `I/confhist/view.go` | `TestSearch`; e2e "a search is in no address" |
| Undo a file, a change or a date, by IDs | DONE, decided (P-045) | `I/confhist/plan.go`, `apply.go` | `TestUndo`, `TestBrokerParams`; e2e "sends ids only" |
| Refused when the file changed again; the state before is kept | DONE | `I/confhist/apply.go` | `TestUndoRefusesAChangedFile` |
| Atomic, never through a link | DONE | `I/confhist/apply.go` | `TestNoLinkFollowed` |
| Checked before it goes live | DONE, decided (P-051) | `I/confhist/check.go` | `TestBrokerUndo`; e2e "a check refuses says why" |
| Names the service to reload, reloads nothing alone | DONE, decided (P-053) | `W/components/confhist/UndoDialog.svelte` | e2e "reloads nothing by itself" |

## C2. Updates explained

Reach it: **Updates** (`#/updates`), or `hearth updates`.

| Item | Status | Where | Proof |
|---|---|---|---|
| One main reason per package, evidence and fix | DONE, decided (P-057) | `I/updwhy/why.go` | `TestLook`, `TestWhyNot`; itest `updates` |
| Held, with since when, and Unhold | DONE | `I/updwhy/why.go` | `TestLook`; e2e "the fixes do what they say" |
| Pinned: file, line, priority | DONE | `I/updwhy/sources.go` | `TestPins`, `TestParsePolicy` |
| Needs packages added or removed; blocked, as a chain | DONE, decided (P-058) | `I/updwhy/why.go` | `TestChain`, `TestParseSim` |
| Only in a source that is off | DONE | `I/updwhy/why.go` | `TestLook` |
| Broken sources by kind, with file and line | DONE, decided (P-059) | `I/updwhy/check.go`, `sources.go` | `TestCheck`, `TestParseCheck`, `FuzzSources`; itest `updates` |
| Old lists, no security source, mixed releases | DONE, decided (P-064) | `I/updwhy/worker.go` | `TestLookSystem`, `TestSecurityLabel` |
| Installed by hand or source gone; phased | DONE | `I/updwhy/why.go` | `TestLook` |
| unattended-upgrades and its last failure | DONE | `I/updwhy/unattended.go` | `TestUnattended` |
| Hissa holds it; old version still runs; dpkg interrupted, with repair | DONE, decided (P-061) | `I/updwhy`, `I/updates` | `TestView`, `TestActions`; itest `updates` "the repair is one fixed command" |
| Clean locale, own low-priority process, no translated text read | DONE, decided (P-056) | `I/updwhy/worker.go` | itest `updates` "the answer is the same in"; `FuzzAnswers` |
| What is new: versions, size, changelog, CVE, NEWS | DONE, decided (P-063) | `I/updwhy/changelog.go`, `W/components/updates/NewsPanel.svelte` | `TestChangelog`, `TestReadNotes`, `FuzzChangelog`, `TestNews` |
| The computed summary | DONE | `I/updwhy/notes.go` | `TestMajor`, `TestView` |
| Offline or metered: said, and fetched anyway on a click | DONE | `I/updates` | `TestCheckMetered` |
| Refresh, simulate, explain, point, download, install, health check; one password | DONE, decided (P-062) | `W/components/updates/UpdateDialog.svelte` | e2e "runs its steps in order and asks once"; "a failed download changes nothing" |

## C3. Restore points

Reach it: **Restore points** (`#/restore`), or `hearth restore`. In an emergency:
`hearth-rescue`.

| Item | Status | Where | Proof |
|---|---|---|---|
| Light point: list, old packages, config snapshot, kernel, state | DONE | `I/points/make.go`, `state.go` | `TestMakeFromFiles`; itest `points` |
| Old packages from cache, sources, the archive, or packed again | DONE, decided (P-067, P-068) | `I/points/make.go`, `repack.go` | `TestMakeAsksAndFetches`, `TestRepack`, `TestSourceHost`, `TestSaveNoSwappedFile`; itest `points` "dpkg can read a package that was packed again" |
| "Not saved" is said before the update | DONE | `I/points/make.go` | `TestMakeSpaceAndTime`; e2e `updates` |
| Asks before 200 MB or a metered network | DONE | `I/restore` | `TestCreateAsks`; e2e "a point asks before it uses a metered network" |
| Light rollback with preview, in a unit of its own | DONE, decided (P-071) | `I/points/plan.go`, `broker.go` | `TestPlanRules`, `TestRollback`; itest `points` "the exact old versions are back" |
| Core packages and databases stay | DONE, decided (P-066, P-080) | `I/points/plan.go` | `TestPlanRules`; itest `points` "the core package and the database stayed" |
| Full points: snapper on Btrfs, a copy elsewhere | DONE, decided (P-076, P-077, P-078): Hearth's own copy in place of Timeshift | `I/fullpoint/make.go`, `tree.go`, `safe.go` | `TestSnapper`, `TestRestore`; vm `full` on L1 to L4 |
| What is not supported is said, light points go on | DONE | `I/fullpoint/machine.go` | `TestReady`; e2e "where full points are not possible"; itest `fullpoints` |
| Readiness check, with bind mounts counted | DONE, decided (P-158) | `I/fullpoint/ready.go`, `W/components/restore/FullSetup.svelte` | `TestReady`, `TestMounts`, `FuzzMounts`; vm `full` "both bind mounts are found" |
| Docker's data never in a point, never touched | DONE, decided (P-079) | `I/fullpoint/skip.go` | `FuzzSkip`; vm `full` "the container runs", "and has its data, of before and of afterwards" |
| Separate /boot, kernel and modules checked | DONE | `I/fullpoint/restore.go` | `TestRefusals`; vm `full` on L4 |
| Automatic before large updates, one a day | DONE | `I/restore`, `W/components/updates/UpdateDialog.svelte` | `TestMakeUnattended`, `TestFullActions` |
| Keep 5 and 20, last 15% of the disk, pin | DONE, decided (P-072, P-084) | `I/points/store.go`, `I/fullpoint/store.go` | `TestKeep`, `TestKeepPinDelete`, `TestSweepKeepsSharedFiles` |
| snapper's own points are adopted | DONE | `I/fullpoint/make.go` | `TestSnapper`; vm `full` on L2 and L3 |
| Full rollback: preview, typed word, light point first, restart by hand | DONE, decided (P-081, P-085) | `I/fullpoint/restore.go`, `W/components/restore/FullRollback.svelte` | `TestRestore`, `TestRefusals`; vm `full` "a light point was made first" |
| A cut is finished at the next start | DONE, decided (P-082) | `I/fullpoint/restore.go` | `TestCut`; vm `full` "the cut one was finished from the boot menu" |
| No link or swapped folder is followed | DONE, decided (P-157) | `I/fullpoint/safe.go` | `TestRestoreFollowsNoSwappedFolder`, `TestCopyFollowsNoSwappedFolder`, `TestSetRightsFollowsNoLink` |
| apt's hook: by consent, exits 0, 20 seconds, no lock | DONE, decided (P-069, P-083) | `I/points/hook.go` | `TestHook`, `FuzzHook`; itest `points` "an update with plain apt works" |
| Health check after every update, never back by itself | DONE, decided (P-070, P-073) | `I/points/state.go`, `I/restore` | `TestCompare`, `TestListening`, `TestWatchTellsOnce`; itest `points` "nothing was rolled back by itself" |
| `hearth-rescue` from a text console and recovery mode | DONE, decided (P-074, P-081) | `cmd/hearth-rescue`, `I/fullpoint/rescue.go`, `I/grubcfg` | `TestMenu`, `TestChooseOnce`; itest `fullpoints` "in plain letters"; vm `full` |
| Rescue card for this machine | DONE | `W/components/restore/RescueCard.svelte` | `TestCard`; e2e `restorefull` |

## C4. Backups

Reach it: **Backups** (`#/backups`), or `hearth backup`.

| Item | Status | Where | Proof |
|---|---|---|---|
| restic as the user, low priority, memory limit, JSON only | DONE, decided (P-087, P-088) | `I/restic`, `I/filebackup/work.go` | `TestReal`, `FuzzLines`; itest `backups` "it runs in a unit of the user's own, with little weight" |
| Folders with sizes, what is left out and what that saves | DONE, decided (P-091, P-096) | `I/filebackup/look.go` | `TestLook`, `FuzzPatterns`; itest `backups` "what git and Fusha call rebuildable stays out" |
| Eight kinds of place | DONE, decided (P-097, P-098) | `I/restic`, `W/components/backups/Setup.svelte` | `TestTargets`, `FuzzTarget`; itest `backups` (SFTP, S3, REST, rclone); vm `backups` (NTFS) |
| Refused inside the source; same disk in red | DONE, decided (P-092, P-093) | `I/diskid`, `I/filebackup/plan.go` | `TestInsideByMount`, `TestSame`, `TestOf`; vm `backups` "a place that a bind mount shows inside the files" |
| Daily, when plugged in, by hand; battery, metered, missed runs | DONE | `I/filebackup/service.go` | `TestDue`; vm `backups` "plugged in again: a run starts by itself" |
| A power cut loses nothing | DONE, decided (P-095) | `I/filebackup/work.go`, `I/restic` | `TestCut`, `TestUnlockGhost`; vm `backups` "nothing that was stored is damaged" |
| Password: strong, never in arguments; kit typed back | DONE, decided (P-089, P-090) | `I/filebackup/keys.go`, `kit.go` | `TestPasswordAndKeys`, `TestKit`; itest `backups` "not in any argument", `secrets` |
| The kit works without Hearth; warning when its only copy is inside | DONE | `I/filebackup/kit.go`, `W/components/backups/Kit.svelte` | `TestKit`, `TestRootKit`; itest `kit`, in a container without Hearth |
| Keep 7, 4, 12; pruning stops on a failure or an unusual run, with an alert | DONE, decided (P-094) | `I/proof/save.go`, `runs.go` | `TestUnusual`, `TestTroubles` |
| "Last proven restore" is the headline | DONE, decided (P-100) | `W/routes/Backups.svelte` | `TestProof`; e2e `backups-restore` |
| Structure weekly; data in slices | DONE, decided (P-101) | `I/proof/test.go` | `TestDueTests`; itest `proof` |
| A real restore of a sample, with databases and archives checked | DONE, decided (P-102) | `I/proof/sample.go`, `files.go` | `TestChoose`, `TestSampleAlarm`; itest `proof` |
| Full rehearsal | DONE | `I/filebackup/prove.go` | itest `proof`; vm `system-backup` "a full rehearsal passes" |
| Failed is an urgent alert, not run is never passed | DONE, decided (P-103, P-104) | `I/proof`, `I/filebackup/service.go` | `TestBroken`, `TestProof`; itest `proof` (a flipped byte, a missing pack, a wrong password) |
| Browse, search, versions, preview | DONE | `I/filebackup/browse.go`, `content.go`, `W/components/backups/Browse.svelte` | `TestBrowse`, `TestPeek`, `FuzzAsk`; e2e `backups-restore` |
| Restore to a new folder; in place with a typed word, old files to the Trash | DONE | `I/filebackup/browse.go` | `TestMayReplace`; e2e `backups-restore` |
| The system's own backup | DONE, decided (P-105, P-106, P-107, P-109) | `I/sysbackup`, `W/components/backups/System.svelte` | `TestWhole`, `TestSetup`, `FuzzSetup`; itest `proof`; vm `system-backup` "the app runs again" |

## C5. Flatpak permissions

Reach it: **App permissions** (`#/permissions`), or `hearth permissions`.

| Item | Status | Where | Proof |
|---|---|---|---|
| Every app in plain words, grouped, with where a right comes from | DONE | `I/flatperm/rights.go`, `W/components/flatperm/AppRights.svelte` | `TestCombine`, `TestInstallsAndRunning`; e2e `flatperm` |
| Metadata, overrides at every level, the portal's store | DONE, decided (P-112, P-121) | `I/flatperm/keyfile.go`, `portal.go` | `TestCombine`, `TestDialogsAndReset`, `TestDeadPortal`, `FuzzParseFS` |
| Who can reach what, with side doors | DONE, decided (P-116) | `I/flatperm/rules.go` | `TestVerdictsAndSideDoors` |
| One honest line per app from fixed rules | DONE, decided (P-115) | `I/flatperm/rules.go` | `TestVerdictsAndSideDoors`; itest `flatpak` "and Flatpak agrees" |
| Switches for the user only; what may break; restart offered | DONE, decided (P-114, P-117, P-120) | `I/flatperm/edit.go`, `work.go` | `TestEdit`, `FuzzEdit`; itest `flatpak` "now the app really cannot read it" |
| Listed, undone to the exact file, back to defaults | DONE, decided (P-113, P-119) | `I/flatperm/service.go` | `TestSwitchAndUndo`; itest `flatpak` "undo brings back the exact file" |
| Alert when an update adds a right | DONE, decided (P-118) | `I/flatperm/service.go` | `TestAnUpdateThatAddsARight`; itest `flatpak` |
| Conditional rights and unknown keys are text | DONE | `I/flatperm/keyfile.go` | `TestCombine`; e2e `flatperm` |
| Other programs, listed once | DONE | `W/routes/FlatpakRights.svelte` | e2e `flatperm` |

## C6. Samba and Tailscale

Reach them: **Shared folders** (`#/shares`), **Tailscale** (`#/tailscale`), or
`hearth shares` and `hearth tailscale`.

| Item | Status | Where | Proof |
|---|---|---|---|
| Shares, rights, guests, who is connected, SMB1, networks, problems | DONE | `I/samba/api.go`, `conf.go`, `I/sambaroot` | `TestView`, `FuzzConf`, `TestUserShares`, `FuzzParse`; itest `samba` |
| Only user shares, guests off | DONE, decided (P-122, P-124) | `I/samba/service.go` | `TestShare`; itest `samba` "guests are off in Samba's own file" |
| Group and Samba password as clicks of their own | DONE, decided (P-123, P-127) | `I/sambaroot`, `W/routes/Shares.svelte` | `TestQuestions`, `TestTryAndPassword`; itest `samba` "the password is in no log of the system" |
| Address per system, QR code, a real test | DONE, decided (P-126, P-131) | `W/components/shares/ShareCard.svelte` | `TestTryAndPassword`; itest `samba` "another device opens it with the password" |
| Never the home, hidden folders, the system, or keys | DONE, decided (P-125) | `I/samba/folder.go` | `TestFolder`; e2e "a refusal is in words, with the file it is about" |
| Firewall: a question of its own, local network only | DONE | `W/routes/Shares.svelte`, `I/firewall` | e2e `shares`; itest `samba` "the other device is kept out" |
| Tailscale: state, devices, relay, exit node, routes, expiry, health | DONE, decided (P-128) | `I/tailnet` | `TestVersions`, `TestStrange`, `FuzzAnswers`; itest `tailnet` on a live connection |
| Alert 7 days before the sign-in ends | DONE | `I/tailnet/service.go` | `TestService` |
| Serve and funnel; funnel is red in Security | DONE | `I/tailnet`, `I/posture` | `TestVersions`; e2e `shares` |
| netcheck on request | DONE | `I/tailnet/service.go` | `TestNetcheck` |
| Other people's names hidden | DONE, decided (P-130) | `I/tailnet/service.go` | `TestService`; itest `tailnet` "nor anywhere else in the answer" |
| Changes nothing, shows the command | DONE | `W/routes/Tailscale.svelte` | e2e "nothing is changed" |

## C7. AI clients

Reach it: **AI clients** (`#/ai`), or `hearth ai`.

| Item | Status | Where | Proof |
|---|---|---|---|
| Official SDK, `hearth mcp` and `POST /mcp`, no new listener | DONE, decided (P-132) | `I/mcp/server.go`, `cmd/hearth` | itest `mcp` "still only on loopback" |
| Current and older versions; plain text too | DONE | `I/mcp/server.go` | `TestVersions` |
| Off at first, Pause all | DONE | `I/mcp/api.go`, `W/routes/AiClients.svelte` | itest `mcp` "off at first"; e2e `ai` |
| A token, groups, privacy, expiry and Revoke per client | DONE, decided (P-137) | `I/mcp/clients.go` | `TestStore`, `TestWhoMayCall`; itest `mcp` "its token opens nothing any more" |
| Host, Origin, token, rate, size | DONE, decided (P-135) | `I/mcp/server.go` | `TestWhoMayCall`, `FuzzCheck`; itest `mcp` "a web page of another origin is refused" |
| A stable port | DONE | `cmd/hearthd` | `TestLoadConfigFirstRun`; e2e `ai` |
| Every tool of the list, small and paged, marked read-only | DONE, decided (P-140, P-144) | `I/mcp/tools.go`, `area.go` | `TestArguments`, `FuzzTools`; itest `mcp` asks each one |
| Ready prompts | DONE | `I/mcp/server.go` | `TestVersions` |
| No way to a change | DONE, decided (P-134) | `I/mcp`, `I/readonly` | `TestImports`, `TestMark`, `TestMCPOnlyReads`; itest `mcp` "and none changed a thing" |
| Secrets masked, names replaced | DONE, decided (P-138, P-139) | `I/mcp/private.go` | `TestPrivacy`, `TestHide`, `FuzzHide`; itest `secrets` |
| Says where it goes, per client | DONE | `W/components/ai/ClientCard.svelte` | e2e `ai` |
| Every call listed; what was sent for an hour | DONE | `I/mcp/sent.go`, `W/components/ai/CallList.svelte` | `TestStore`; e2e "a client is added, reads, is watched, paused and revoked" |
| Text of others is marked as data | DONE | `I/mcp/shape.go` | `TestPrivacy` |
| Snippets for nine programs and any other, with a test | DONE, decided (P-136, P-141, P-142, P-143) | `W/components/ai/Connect.svelte`, `W/lib/mcp.ts` | `test/mcp/run.sh` with the real programs that can run here |
| What does not work is said | DONE | `W/routes/AiClients.svelte` | e2e `ai` |

## C8. Launcher

Reach it: **Launcher** (`#/launcher`), its settings in **Settings > Launcher**, or
`hearth open NAME`.

| Item | Status | Where | Proof |
|---|---|---|---|
| Old tiles moved over with link and check | DONE, decided (P-003, P-020) | migration 0037, `I/homepage` | `TestServicesAPI`; the upgrade test in `check` |
| Add by typing an address | DONE, decided (P-016) | `I/homepage/look.go`, `W/components/launcher/ServiceForm.svelte` | `TestLook`, `TestCandidates`; e2e "typing nothing but its address" |
| Hosts, changed in one place | DONE | `I/homepage/api.go` | `TestAddressesHostsAndHelpers`; e2e "a host moves all its services" |
| More than one address | DONE | `I/homepage/check.go` | e2e "a second address opens when the first is off" |
| "What runs on this address?" | DONE | `I/homepage/ports.go`, `W/components/launcher/FindDialog.svelte` | `TestPorts`; e2e "looks at one address on a click" |
| Found on this machine; a new container is one quiet line | DONE | `I/homepage/suggest.go` | `TestSuggest`, `TestNewContainers`, `TestRealDocker` |
| Labels, as suggestions, never with a secret | DONE, decided (P-041) | `I/homepage/labels.go` | `TestLabels` |
| Import from Homepage, Dashy, Homer, Heimdall and bookmarks | DONE, decided (P-007, P-038, P-039, P-040, P-042): Homarr has no documented export | `I/homepage/importer.go`, `dashboards.go`, `yaml.go` | `TestImportHomepage`, `TestImportDashy`, `TestImportHomer`, `TestImportHeimdall`, `TestImportBookmarks`, `TestYAMLLimits`, `FuzzImport` |
| Plain links, menu, allowed schemes only | DONE | `I/homepage/link.go`, `W/components/launcher/ServiceTile.svelte` | `TestLinks`, `FuzzValidLink`; e2e "the menu edits, pauses and deletes, with undo" |
| The box: filter, typos, Arabic letters, Enter, Esc, digits, `Ctrl K` | DONE | `W/lib/launch.ts` | `launcher.test.ts`; e2e "the box finds, opens by Enter" |
| Open what was typed, or search the web with prefixes | DONE, decided (P-015) | `W/lib/launch.ts`, `W/components/launcher/SearchCard.svelte` | `launcher.test.ts` |
| `/go/<name>` and `hearth open` | DONE, decided (P-017, P-029) | `W/App.svelte`, `cmd/hearth` | itest `check` |
| Eight states, with response time and last change | DONE, decided (P-013, P-018, P-019) | `I/homepage/probe.go`, `check.go` | `TestProbeStates`, `TestOneFailureIsNoAlert` |
| Checks only while seen, alerts every 5 minutes, waits after sleep | DONE | `I/homepage/check.go` | `TestNoPageNoCheck`, `TestBackgroundAlerts`, `TestSettle` |
| "Why can't I open it?" | DONE | `I/homepage/why.go`, `W/components/launcher/WhyDrawer.svelte` | `TestWhy`, `TestNeighbours`; e2e "Why? names the reason" |
| Helpers of an app | DONE | `I/homepage/check.go` | `TestAddressesHostsAndHelpers` |
| A certificate is remembered; a change is an alert | DONE, decided (P-014) | `I/homepage/probe.go` | `TestCertificateChangeIsReported` |
| Live cards: one engine, 35 apps, a custom card | DONE, decided (P-035, P-036, P-037, P-043) | `I/homepage/card.go`, `I/homepage/cards`, `W/components/launcher/CardEditor.svelte` | `TestEveryCard`, `TestCardsDoc`, `FuzzCard`; `TestRealApp` with the apps named in `CARDS.md` |
| Numbers of containers here | DONE | `W/components/launcher/CardNumbers.svelte` | e2e `launcher-cards` |
| Clock, note, weather | DONE, decided (P-032) | `W/components/launcher/ExtraCards.svelte` | `TestWeather`; e2e `launcher-arrange` |
| A failed card keeps its last numbers | DONE | `I/homepage/cards.go` | `TestCardFailures`; e2e "the last numbers stay with their age" |
| Groups, pages, drag and keys, undo, Cancel, sorting | DONE, decided (P-023, P-024) | `W/components/launcher/Arrange.svelte`, `I/homepage/arrange.go` | `TestLayoutAPI`, `FuzzLayout`; e2e "Cancel and undo are exact" |
| Sizes, columns, colours, background with enough contrast | DONE, decided (P-027, P-028) | `W/components/launcher/LookDialog.svelte`, `I/homepage/picture.go` | `TestBackground`; e2e `launcher-arrange` |
| Favourites on Home; 200 services in under 300 ms | DONE, decided (P-022) | `W/components/launcher/HomeServices.svelte` | e2e "200 services open in under 300 ms" |
| Icons: built in, uploaded, the app's own, a collection | DONE, decided (P-008, P-025, P-026) | `I/homepage/icons.go`, `fetch.go` | `TestCollection`, `TestIconFormats`, `TestSanitizeSVG`, `FuzzDecodeICO`; e2e "everything shows with the network off" |
| Demo view and three exports | DONE, decided (P-030, P-031) | `W/components/launcher/TakeCard.svelte` | e2e "the exported page opens without Hearth and holds no key" |
| Connects only where it should, to the address it checked | DONE | `I/homepage/net.go` | `TestDialerPinsTheCheckedAddress`, `TestDialerRefuses`, `TestForbidden`, `FuzzDialer` |
| Keys only for the address they were saved for | DONE, decided (P-034) | `I/homepage/keys.go` | `TestKeys`, `TestShownMasksKeys`; e2e "a key does not follow the service to a new address" |
| What is left out is in the guide | DONE | `docs/modules/launcher.md` | |

## D. Root's part and the data

| Item | Status | Where | Proof |
|---|---|---|---|
| Every new method listed before code | DONE | `DECISIONS.md` P-011 | |
| IDs only, refused before the password | DONE, decided (P-153) | `I/confhist`, `I/points`, `I/fullpoint`, `I/sysbackup`, `I/sambaroot` | `test/pentest/brokerprobe` as a member of the group, on the installed package |
| `auth_admin` without keep where asked | DONE | `packaging/` | itest `updates` "it asks every time (auth_admin, no keep)" |
| Long work in sandboxed units of their own | DONE | `packaging/` | itest `proof` "unit exposure level at most 3.0", `points` "the broker gained no capability for it" |
| New invariants S27 to S37 | DONE | `docs/SECURITY-INVARIANTS.md` | |
| Migrations 0037 to 0043 only | DONE | `I/store/migrations` | the upgrade from 1.10.0 in a container |
| Purge removes hooks and units, keeps the user's copies and says where | DONE, decided (P-108): purge asks no question, it keeps and says so | `packaging/` | itest `check` "purge keeps the config history", "and says where" |
