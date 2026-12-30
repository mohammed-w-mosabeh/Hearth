# Cache catalog: what was checked

Checked on 2026-12-22. The entries are in `internal/fusha/catalog/data/`. Each names its source and says whether it was run or read:

- **run**: the tool was installed at the version named, filled its cache in an empty home, and the command (or the removal of the folder) was measured.
- **source**: the folder and the command were read in the tool's own code or documentation.

## Commands that are not what they look like

Six official commands are not used, because of what they do or do not do.

| Command | What happened | What Fusha does |
|---|---|---|
| `deno clean` | Deletes the whole Deno folder, with the `localStorage` and KV databases of the user's programs | Holds `npm`, `remote` and `gen` only |
| `dart pub cache clean` | Deletes the whole pub cache, with globally activated programs | Holds `hosted` and `git` only |
| `hf cache prune` | Deleted a complete model that no branch pointed at, as one downloaded by commit is | Removes models one by one, as chosen |
| `poetry cache clear --all` | Left the downloads in place (2.5.3). The cache folder also holds virtual environments by default | Holds `artifacts` and `cache` only |
| `yarn cache clean` | Means something else in Yarn 1 and in Yarn 2 and later | Holds the Yarn 1 folder |
| `cargo clean gc` | Exists only on nightly (1.97.0) | Holds Cargo's download folders |

## Folders that need care

- **Bun:** the global store is a folder inside the cache, and projects link to it. The entry is locked while that folder has anything in it.
- **Yarn 4:** Plug'n'Play projects read packages from the global cache while they run.
- **uv:** its documentation says never to change the cache by hand, so without the `uv` command there is no fallback. `uv cache prune` frees only what is unused.
- **pnpm:** `pnpm store prune` frees only packages no project uses. Projects hard-link to the store.
- **Conda:** environments made with soft links break when packages go.
- **Maven:** `~/.m2/repository` also holds what `mvn install` put there. It is `restorable`, never a plain download.
- **VS Code and Cursor:** the storage of a workspace that no longer exists can hold chat history. It is `restorable`, never preselected.
- **Go:** module folders are read-only (`dr-xr-xr-x`), so deleting a held one has to add write permission first.
- **Claude Code:** its documentation lists what is lost with each folder. Only folders listed as losing nothing are in the catalog.
