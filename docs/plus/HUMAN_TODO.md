# For the owner

In order of importance. Everything else is done.

1. **On your real machine, first of all** (nothing here was tried on it):
   1. Install the package: `sudo apt install ./hearth_1.11.0_amd64.deb`, in the folder with the file and `SHA256SUMS`, after `sha256sum -c SHA256SUMS`.
   2. Open Settings > Launcher and import your old dashboard, or add your first address.
   3. Open Backups, run the first backup and save its recovery kit. Keep a copy that is not on this computer.
   4. Open Restore points, read the readiness check, and make the first full point.
   5. Print the rescue card, or save it to your phone.
2. **Run the checks on GitHub.** None ran there during the build. Open Actions, choose the newest CI run on `main` and press "Re-run all jobs".
3. **Publish the releases.** The build machine may not push tags or make releases (HTTP 403). In a clone of the private repository, for 1.11.0:
   `git tag -a v1.11.0 -m "Hearth 1.11.0" main && git push origin v1.11.0`, then
   `gh release create v1.11.0 hearth_1.11.0_amd64.deb SHA256SUMS --title "Hearth 1.11.0" --notes-file CHANGELOG.md`.
   For 1.10.0 see [`docs/fusha/HUMAN_TODO.md`](../fusha/HUMAN_TODO.md).
4. **Two ways I read a budget; tell me if you meant the other.** The 300 KB of the first page are counted without parts that load later (P-021), and the 30 MB of a program are 30 MiB (P-133).
5. **AI programs that were not tried here.** Claude Code, Codex, Gemini CLI and ollmcp were connected for real, with a stand-in for their model. Claude Desktop, Cursor, VS Code, LM Studio and Open WebUI need a desktop or a download that is not possible here, so their text comes from their documentation, and the page says so. If you use one, press "Test connection".
6. **Repository page**: upload `.github/social-preview.png` in the settings, and add the topics listed in [`docs/fusha/HUMAN_TODO.md`](../fusha/HUMAN_TODO.md).
7. **CLAUDE.md is read-only for the build.** Its directory map ends before Fusha: add `internal/fusha`, `internal/homepage`, `internal/confhist`, `internal/updwhy`, `internal/points`, `internal/fullpoint`, `internal/filebackup`, `internal/proof`, `internal/sysbackup`, `internal/flatperm`, `internal/samba`, `internal/tailnet` and `internal/mcp`. Add this line to its block "Security invariants (summary)":
   `8. Config history (S29): content of files that hold secrets is never stored, lines leave the broker masked, undo takes IDs only and asks for the password each time.`
   And this one:
   `9. Updates explained (S30): apt is only asked, never changed; every text from a source is plain text; the repair is one fixed command behind the password.`
   And this one:
   `10. Restore points (S31): hearthd sends names and IDs, never package files or versions; a saved package is used only if its SHA-256 still matches; rolling back asks for the password each time and never happens by itself; apt's hook always lets apt go on.`
   And this one:
   `11. Full restore points (S32): hearthd sends IDs and a yes or no, never a path; the user's files, containers and databases are in no point; going back needs the password, the typed word and a restart the user asks for; hearth-rescue changes nothing without YES.`
   And this one:
   `12. Backups of files (S33): restic runs as the user with fixed arguments; passwords and keys are in backup-keys.json (0600) and never in an argument, log, database or export; no run before the recovery kit is saved; nothing is deleted at the target after a failed or unusual run.`
   And, in the same line 12: `The system's own backup has a password of its own that only root holds; setting it up, showing its kit and restoring ask for the password each time.`
   And this one:
   `13. App permissions (S34): the browser sends IDs and a mode, never a path; only flatpak/overrides/<app> is written, as the user, after a compare; what was there is saved first and undo brings back the exact file; a way out of the sandbox is asked about.`
   And this one:
   `14. Shared folders and Tailscale (S35): user shares only, always with named accounts and no guests, never the whole home or a folder with keys; the Samba password goes over sockets to standard input and is kept nowhere; Tailscale is only read.`
   And this one:
   `15. AI clients (S36): the MCP server only reads, on 127.0.0.1, off by default; each client has its own token that opens nothing else; no web page may call it; secrets are masked, names are placeholders, and each call is in the audit log.`
   And this one:
   `16. No password dialog for nothing (S37): wrong values and IDs that do not exist are refused before polkit is asked.`
