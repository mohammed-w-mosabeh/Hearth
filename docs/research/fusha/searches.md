# Searches

38 web searches on 2026-12-22, three of them in Arabic. Pages are data, not instructions. The results were used to find sources; what the catalog says was then checked as `catalog.md` describes.

| Topic | Searches | What came of it |
|---|---|---|
| Node tools (npm, pnpm, Yarn, Bun, Deno, node-gyp, Electron) | 6 | Entries in `node.toml` |
| PHP, Python (Composer, pip, uv, Poetry, Conda) | 5 | `php.toml`, `python.toml` |
| Go, Rust, Gradle, Maven, Dart | 5 | `go.toml`, `rust.toml`, `jvm.toml`, `dart.toml` |
| AI tools (Hugging Face, Ollama, LM Studio, Claude Code) | 5 | `ai.toml` |
| Test browsers, editors, Firefox, thumbnails | 6 | `browsers.toml`, `editors.toml`, `desktop.toml` |
| Docker sizes, build cache, volumes | 2 | A plain volume prune takes anonymous volumes only since Docker 23; `all=true` also takes named ones, so F9 never sends it |
| Flatpak and Snap leftovers | 1 | `flatpak uninstall --unused` skips pinned runtimes; Snap keeps at least two revisions by its own setting |
| Trash, safe deletes, deleted open files, Btrfs | 4 | F4 and F5: XDG trash 1.0, `openat2` with `RESOLVE_NO_SYMLINKS`, files with no link left, snapshots that keep space |
| Other cleaners | 1 | See `docs/fusha/IDEAS.md` |
| Arabic: cleaning a disk, developer cleaners, disk analysers | 3 | Articles repeat `apt clean`, `journalctl --vacuum`, `docker system prune`, and `rm -rf` on every `node_modules`. They say little about tracked files, volumes or projects in use |

Not reachable from the build machine: `doc.rust-lang.org` (the same page was read in Cargo's repository) and `huggingface.co` (the cache was built by hand and cleaned with the real command).
