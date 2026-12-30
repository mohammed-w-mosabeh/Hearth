# For the owner

1. Get the checks running on GitHub. None ran there during the build.
2. Add the block from section 18 of `docs/specs/fusha.md` to `CLAUDE.md` (the file is read-only for Claude). Leave out its branch and pull request line: see D-001.
3. Upload `.github/social-preview.png` under the repository's Settings, General, Social preview (GitHub has no API for it).
4. In the repository's About box add the topics `disk-usage`, `disk-cleanup`, `developer-tools` and `storage`.
5. Publish release 1.10.0. The build machine may push branches, but not tags or releases. In your clone, after `git pull`:
   `git tag -a v1.10.0 e29df12 -m "Hearth 1.10.0" && git push origin v1.10.0`, then `scripts/release/build.sh --twice` with that tag checked out, and
   `gh release create v1.10.0 dist/hearth_1.10.0_amd64.deb dist/SHA256SUMS --title "Hearth 1.10.0" --notes "See CHANGELOG.md"`.
   The package built here has the SHA-256 `80d6a63d1774bd096f37cb7474387ac2b6257de51cca3ecc1cbd9c6f8ccaa460`; yours should be the same.
6. Install the package on the laptop after F15; it needs sudo.
