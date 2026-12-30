# Fusha build log

## Current phase

None: F0 to F15 are done. Fusha ships in Hearth 1.10.0. `FINAL_REPORT.md` is the summary, `AUDIT.md` the proof, and `HUMAN_TODO.md` what is left for the owner.

## Done

- F0 (2026-12-22): integration map (spec section 3), decisions D-001 to D-011, roadmap, draft rules S16m and S16n, GitHub label, milestone and issues.
- F1 (2026-12-22): 38 searches, 42 catalog entries each run or read at the source, 14 ranked ideas (`docs/research/fusha/`, `IDEAS.md`), loader and validator in `internal/fusha/catalog`, both validators fuzzed 60 s.
- F2 (2026-12-22): 17 products compared, map and ledger chosen, the screens of section 6.3 on invented data in both themes and directions (48 images), no serious axe finding, 13 KB of bundle freed.
- F3 (2026-12-22): scanner in its own unit (400,000 files in 0.7 s and 37 MB on the build machine, the same total as `du`), snapshot decoder and request parser fuzzed 60 s each, map, large files and settings live on the route `fusha`, drill-down in the container's browser test.
- F4 (2026-12-22): whole-disk scan and deleted-but-open files through two broker methods in units of their own, gap bar, Ghost space, growth history, nightly scan; both validators fuzzed 60 s; the container test holds a deleted 1 GB file open and finds it in both places.
- F5 (2026-12-22): the delete engine in `internal/fusha/clean`, plans bound to a hash, hold area in the XDG trash, restore, expiry, review and held screens; large files and old installers can be cleaned. The protected-path rules have a property test and are fuzzed, as is the request parser. The container test swaps a previewed file for a link and holds and restores one in the browser. F4 and F5 share one gate and one commit.
- F6 (2026-12-22): projects with their build output, Git state, last activity, keep pins and `.hearth-keep`, and a rebuild button with a fixed command table. A test covers 28 kinds of project, and one runs forty projects at once. `.hearth-keep`, project markers and the reader of Git's index are fuzzed. The browser test pins, cleans and rebuilds a project.
- F7 (2026-12-22): every catalog entry is found and cleaned by its tool or held; Hugging Face and Ollama models one by one; old JetBrains caches and editor data of folders that are gone; downloads are hidden on a metered network. The container test has npm, pip, Composer and Go clean their own caches.
- F8 (2026-12-22): apt, journal and crash dumps through three broker methods, unused Flatpak runtimes and old Snap revisions through their managers, the Trash by age, links to Uninstall completely for kernels, unneeded packages and leftover settings. Broker params, deletion dates and the findings' own IDs are fuzzed 60 s each. The container test cleans all six in one plan with the real apt and journalctl; Flatpak and snapd are stand-ins there.
- F9 (2026-12-22): Docker images, stopped containers, build cache by age, volumes and long logs, removed through the Docker module; the Space advisor's page, routes and code are gone. A test on a real Docker 29 (`make itest-docker`) builds, prunes and removes, and found two faults the stand-in could not: see D-050 and D-051. The browser test deletes a named volume by typing its name. The protected-path rules, the findings' IDs, the removal's params and the importer are fuzzed 60 s each.
- F10 (2026-12-22): disk alerts say how much comes back, and lead to a plan to review; two actions for automations, one of them opt-in, and the "Disk over 90%" template uses the first with a `{space}` text; a Home row, a figure per disk on the Disks page, "Free up space" in Ctrl+K, `hearth space` and `hearth space scan`; and a screen for a disk with under 5% free. The CLI's arguments are fuzzed 60 s.
- F11 (2026-12-22): axe on every tab in both themes and languages, with a check that no page scrolls sideways; arrow keys in the lists and `r` for the review; exact sizes in tooltips; 1,000,000 files scanned in 1.8 s with 50 MB, the same total as `du`.
- F12 (2026-12-22): read through and measured. Tests that fill the disk found two gaps, both closed (D-063). Coverage: plan 93%, protected paths 98%, hold area 92%; what is left are failures of single system calls. No unused code or strings.
- F13 (2026-12-22): threat model, broker probes as a member of group hearth, a race test that swaps folders while they are deleted (over 600,000 swaps, nothing outside was touched), hostile file names on every tab. All 17 validators fuzzed again for 60 s. One finding: a Trash date with a one-digit hour was read as valid. Only the exact form counts now, and that target then ran 1.4 million times without a finding.
- F14 (2026-12-22): README section with a film, guides in English and Arabic, link check in `make lint`, portfolio page, preview picture. Making the film showed that a restored item had no word for its state; fixed.
- F15 (2026-12-23): every item of the spec checked against the code (`AUDIT.md`), a clean install check in a fresh Debian 13 (`make itest-clean`, 15 checks from the scan to the restore), the report. The container tests of the last phases found four more faults, all fixed: the review that did not open from Home, "73 hours left" of 72, letter shortcuts after a ticked box, and packages for every architecture without a size. Last run: 881 checks in the container, none failed. F11 to F15 share one gate and one commit.

## Decisions made

See `DECISIONS.md`.

## Skipped or blocked

- The 300 KB bundle limit is checked against the first load. The Arabic strings are a file of their own, fetched only in Arabic: about 38 KB more, which would pass the limit if counted. The limit in `CLAUDE.md` names only xterm.js as outside it, so this reading is the owner's to confirm.
- Topics: `PUT /repos/.../topics` answered "Write access to this GitHub API path is not permitted through this proxy" (HTTP 403). It is in `HUMAN_TODO.md`.
- GitHub's checks did not start. No run URL can be recorded.
- Tag and release 1.10.0: pushing the tag and creating the release were both refused (HTTP 403, "not permitted for this session type"). The package is built, twice with the same hash, and the steps are in `HUMAN_TODO.md`.
- `CLAUDE.md` is read-only for Claude, see `HUMAN_TODO.md`.
