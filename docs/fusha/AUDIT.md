# Fusha: audit against the spec

Every item of sections 4.1, 5, 11 and 14 of `docs/specs/fusha.md`, with where it
is and what proves it. DONE means built, reachable from the page or the command
line, and tested. "Decided" means built differently from the text, with the
reason in `DECISIONS.md`.

Short names: `F/` is `internal/fusha/`, `B/` is `internal/broker/`, `W/` is
`web/src/components/fusha/`. "itest" is `test/itest/check.sh`, which runs the
built package in a Debian 13 container; "e2e" is `test/e2e/tests/fusha.spec.ts`,
which it runs in a browser.

## 4.1 What the first version does

### Disk map

| Item | Status | Where | Proof |
|---|---|---|---|
| Parallel scan, allocated blocks, hard links once | DONE | `F/scan/scan.go` | `TestRun`, `TestHardLinksCountOnce`; `scripts/fusha-bench.sh` compares with `du` |
| One file system, skips `/proc` and network mounts | DONE | `F/scan` | `TestExcludedAndMounted`, `TestMounts` |
| Rings, boxes and a sorted list | DONE | `W/Map.svelte` | e2e "a scan fills the map", by keyboard |
| Each folder named for what it is | DONE | `F/scan` | `TestRules`, `FuzzMarkers` |
| Large files | DONE | `F/findings.go` | `TestScanToMap`; e2e "held, listed and restored" |
| Whole-disk scan through the broker | DONE | `B/diskspace.go`, `F/disk.go` | `TestCollapseAndDepth`, `TestWholeDisk`; itest "its total is du's" |
| Where the space went | DONE, decided (D-026, D-064) | `F/disk.go`, `W/Overview.svelte` | `TestGapAddsUp`; itest "the gap bar accounts for the deleted file" |
| Ghost space with a way to restart | DONE | `F/disk.go`, `W/Ghosts.svelte` | `TestGhostsOfTheUser`; itest "with its pid, unit and size" |
| Growth, what grew, markers | DONE, decided (D-025) | `F/disk.go`, `W/Growth.svelte` | `TestNightlyScanAndGrowth`, `TestGrewPicksTheWeek` |

### Projects

| Item | Status | Where | Proof |
|---|---|---|---|
| 20 and more ecosystems and their folders | DONE | `F/scan`, `F/projects.go` | `TestEveryEcosystem` |
| Never what Git tracks, a nested repository or keys | DONE | `F/clean/guard.go` | `TestTrackedFiles`, `TestWhatStays`, `FuzzGitIndex` |
| Last activity from commits, sources and programs | DONE | `F/clean`, `F/projects.go` | `TestProjectGit`, `TestNewestLeavesBuildOutputOut`, `TestFortyProjects` |
| In use is locked | DONE, decided (D-034) | `F/clean` | `TestProjectKeepAndRunning`, `TestFortyProjects` |
| Rebuild hint and button | DONE | `F/rebuild.go` | `TestRebuild`; e2e "cleaned and rebuilt" |
| Shared bytes | DONE | `F/clean` | `TestMeasure`, `TestWhatIsTicked` |
| Keep pins and `.hearth-keep` | DONE | `F/projects.go` | `TestKeepPins`, `TestParseKeep`, `FuzzParseKeep` |
| Projects table | DONE | `W/Projects.svelte` | e2e "cleaned and rebuilt" |

### Tool caches

| Item | Status | Where | Proof |
|---|---|---|---|
| Catalog with each tool's variables and command | DONE, decided (D-012) | `F/catalog` | `TestEmbeddedCatalog`, `TestEveryCatalogEntryIsFound`, `TestToolCommands` |
| AI models by name and revision | DONE, decided (D-037, D-038) | `F/caches.go` | `TestModels`, `FuzzModelFiles` |
| Old editors, orphaned workspace storage | DONE | `F/` | `TestOldEditors` |
| Version managers, listed only | DONE | `F/catalog/data/editors.toml` | `TestWhatIsTicked`, `TestEveryCatalogEntryIsFound` |
| Old installers | DONE, decided (D-031) | `F/findings.go` | `TestPlanHoldAndRestore` |
| Thumbnails and browser caches | DONE | `F/catalog/data` | itest "the thumbnails are held" |
| Cost of a download, hidden when metered | DONE | `F/findings.go`, `W/List.svelte` | `TestMeteredHidesDownloads` |
| A running tool locks its cache | DONE | `F/caches.go` | `TestALockedCache`, `TestProjectKeepAndRunning` |

### System and packages

| Item | Status | Where | Proof |
|---|---|---|---|
| apt | DONE, decided (D-043) | `B/space.go` | `TestAptClean`; itest "apt's download is gone" |
| Journal | DONE | `B/space.go` | `TestJournalVacuum`; itest "the old journal files are gone" |
| Core dumps | DONE | `B/space.go` | `TestCoreDumpClean`; itest "the old crash dump is gone" |
| Unused Flatpak runtimes, old Snap revisions | DONE, decided (D-046) | `F/junk.go` | `TestSystemPlan`; itest "the runtime is gone", "the old snap revision is gone" |
| Trash by age, with a typed word | DONE, decided (D-045) | `F/clean/trash.go` | `TestEmptyOnlyWhatIsOld`, `FuzzDeletionDate`; itest "only the old item left the trash" |
| Btrfs snapshot warning | DONE | `F/disk.go`, `W/Review.svelte` | `TestKeepsSnapshots`, `TestWholeDisk` |

### Docker

| Item | Status | Where | Proof |
|---|---|---|---|
| Sizes, unique and shared | DONE | `internal/docker`, `F/docker.go` | `TestDockerFindings`, `TestRealDocker` |
| Images, containers and build cache by age | DONE, decided (D-050, D-051) | `F/docker.go` | `TestRealDocker` in `make itest-docker` |
| Volumes: unnamed red, named alone, apps' protected | DONE, decided (D-049) | `F/docker.go` | `TestDockerPlan`, `TestSpaceRemove`; e2e "a named volume goes only by itself" |
| Large logs and their limit | DONE, decided (D-053) | `F/docker.go`, `internal/stacks` | e2e "a named volume goes only by itself" opens the container |

### Safety and restore

| Item | Status | Where | Proof |
|---|---|---|---|
| Four labels and a lock | DONE | `F/findings.go`, `web/src/lib/fusha.ts` | `TestWhatIsTicked`, `fusha.test.ts` |
| Plan with both totals | DONE | `F/plan.go`, `W/Review.svelte` | `TestPlanHoldAndRestore` |
| Hold for days, restore, then delete | DONE | `F/clean`, `F/held.go` | `TestRestoreBringsBackEverything`, `TestExpireDeletesOnlyItsOwn` |
| Emergency mode under 5% | DONE, decided (D-060) | `W/Emergency.svelte` | `TestEmergencySkipsTheHoldOnlyForWhatComesBack` |

### In the rest of Hearth

| Item | Status | Where | Proof |
|---|---|---|---|
| Disk alerts carry a plan | DONE, decided (D-056) | `internal/alerts`, `F/actions.go` | `TestPreparePlanLooksAgain`, `TestOffer` |
| Two actions, nothing permanent unattended | DONE, decided (D-055, D-057) | `F/actions.go` | `TestHoldRebuildable`, `TestRulesHoldOnly`; itest "the rule's action holds it" |
| Home row, Disks figure, Ctrl+K, `hearth space` | DONE, decided (D-058, D-059) | `web/src/routes`, `cmd/hearth` | e2e "from Home to a finished cleanup"; itest "space answers" |
| Drawer for any finding | DONE, decided (D-065) | `web/src/components/inspect/FindBody.svelte` | e2e "held, listed and restored" |

## 5 Safety model

| Rule | Status | Where | Proof |
|---|---|---|---|
| 5.1 Preselection by label, size, network and confidence | DONE | `tick` in `F/projects.go` | `TestWhatIsTicked` |
| 5.2 Protected paths, one function | DONE | `F/clean/guard.go` | `TestGuardProperties`, `FuzzGuard` |
| 5.2 Named and app volumes | DONE | `F/docker.go`, `B/dockerspace.go` | `TestDockerPlan`, `FuzzSpaceRemove` |
| 5.3 Token bound to the plan, once, 10 minutes | DONE | `F/plan.go` | `TestPlansThatAreRefused`; itest "the used token is refused" |
| 5.3 Order of the steps | DONE, decided (D-039) | `F/plan.go` | `TestToolCommands`, `TestSystemPlan` |
| 5.3 Looked at again right before the move | DONE | `F/clean/fs.go` | `TestSwapsAreRefused`, `TestSwapDuringTheMove`, `TestRacesNeverLeadOutside`; itest "swapped for a link is refused" |
| 5.3 Stops at the first failure | DONE | `F/plan.go` | `TestAWorkerThatFails`, `TestSystemPlanRefused` |
| 5.3 One audit entry a step, on the timeline | DONE | `F/plan.go`, `internal/changes` | `TestPlanHoldAndRestore`; `TestARunThatCannotBeRecorded` |
| 5.4 Rename into the Trash of the same disk | DONE, decided (D-029) | `F/clean/fs.go` | `TestTrashOnItsOwnDisk`, `TestTrashOfAnotherDisk` |
| 5.4 Daily job deletes only what it held | DONE, decided (D-006) | `F/held.go` | `TestExpireDeletesOnlyItsOwn`, `TestEmptyLeavesWhatIsHeld` |
| 5.4 Restore never overwrites | DONE | `F/held.go` | `TestRestoreNeverOverwrites`, `TestRestoreFindsAName` |
| 5.5 Root only through the broker | DONE | `B/space.go`, `B/diskspace.go`, `B/dockerspace.go` | itest "refused without polkit authorization" |
| 5.5 Unattended: two actions only | DONE | `F/actions.go` | `TestRulesHoldOnly` |
| 5.5 Every input fuzzed | DONE | see section 14, F13 | the fuzz stage of the gate |
| 5.5 Rebuild only after showing the command | DONE | `F/rebuild.go` | `TestRebuild` |

## 11 APIs, broker methods and catalog

The routes live under `/api/v1/fusha/` (D-021).

| Item | Status | Where | Proof |
|---|---|---|---|
| Summary, scans, tree, findings, projects | DONE, decided (progress by the live topic and the summary, not `GET scans/{id}`) | `F/handler.go` | `TestScanToMap`, `TestOneScanAtATimeAndCancel`, `TestBadRequests` |
| Plans, execute, ops, restore | DONE | `F/handler.go` | `TestPlansThatAreRefused`, `FuzzRequests` |
| Keep, rebuild, ghost, growth | DONE | `F/handler.go` | `TestKeepPins`, `TestRebuild`, `TestGhostsOfTheUser`, `TestNightlyScanAndGrowth` |
| Read-only token reads the summary only | DONE | `internal/api` | itest "a token cannot list what was found" |
| No path from the browser | DONE | `F/handler.go` | itest "the API takes no path" |
| `hearth space` and `scan` | DONE, decided (D-058) | `cmd/hearth` | `FuzzArgs`; itest "space scan stays in the home" |
| `space.scan_mount`, `space.deleted_open_files` | DONE, decided (D-023, D-024) | `B/diskspace.go` | `TestScanMountRefusesBadParams`, `FuzzScanMountParams` |
| `space.apt_clean`, `space.journal_vacuum`, `space.coredump_clean` | DONE, decided (D-042) | `B/space.go` | `TestSpaceParams`, `FuzzSpaceParams` |
| Catalog format, one proof per entry | DONE, decided (D-002, D-013) | `F/catalog` | `TestEntryNeedsItsProof`, `TestParseRefuses`, `FuzzParse` |
| Programs called, no code copied | DONE | `THIRD_PARTY_NOTICES.md` | the notices check in `make lint` |

## 14 Phases

| Phase | Status | Proof of its acceptance |
|---|---|---|
| F0 | DONE | Section 3 has no empty cell; `ROADMAP.md` lists F0 to F15; issues and milestone exist |
| F1 | DONE | `docs/research/fusha/`; `TestEntryNeedsItsProof`; `IDEAS.md` |
| F2 | DONE | `docs/design/fusha/`; axe runs with the pictures |
| F3 | DONE | `scripts/fusha-bench.sh`; `TestLoopsAndUnreadableFolders`, `TestHardLinksCountOnce` |
| F4 | DONE | itest: 1 GB deleted and held open, with pid and size; `TestScanMountRefusesBadParams` |
| F5 | DONE | `TestRestoreBringsBackEverything`, `TestSwapsAreRefused`, `TestPlansThatAreRefused`; itest swap attack |
| F6 | DONE | `TestFortyProjects`, `TestEveryEcosystem` |
| F7 | DONE | itest: the installed tools' caches shrink; `TestModels`, `TestMeteredHidesDownloads` |
| F8 | DONE | `TestSpaceParams`; itest: one action for three cleanups, only the old item leaves the Trash |
| F9 | DONE | `make itest-docker`; e2e named volume |
| F10 | DONE | `TestRulesHoldOnly`; `make bench` with 20 automations; itest token refused |
| F11 | DONE | e2e "axe on every tab" in both themes and languages; 1,000,000 files, see `portfolio/README.md` |
| F12 | DONE | `make lint` clean; coverage of plan, hold and protected paths over 90% |
| F13 | DONE | `THREATS.md`; `test/pentest/brokerprobe/space.go`; `TestRacesNeverLeadOutside`; `xss.spec.ts` |
| F14 | DONE, with two steps for the owner | README, guides, pictures, film. The preview picture is uploaded by hand; the topics were refused here (HTTP 403) |
| F15 | DONE, publishing blocked | this page; the clean install check; `FINAL_REPORT.md`. The package of 1.10.0 is built and reproducible, but the build machine may not push tags or create releases (HTTP 403) |

## Not built here, and why

- **GitHub's own checks** did not start during the build. The
  same steps run on the build machine before every push (D-011).
- **The tag and the release** on GitHub: blocked in the same way; the owner's steps are
  in `HUMAN_TODO.md`.
- **Topics** on GitHub: blocked. The build machine's access refused the request.
- **No open pull request.** The owner asked for direct pushes to `main`.
