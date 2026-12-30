# Fusha ideas

Ranked: **now** goes into the phase named, **later** waits, **never** is refused.

| # | Idea | Rank | Reason |
|---|---|---|---|
| 1 | Say what an official command would really delete, and refuse the ones that take data (`deno clean`, `dart pub cache clean`, `hf cache prune`) | now, F7 | Found by running them |
| 2 | "Frees up to" for commands that keep what is in use (pnpm, uv, Conda) | now, F7 | The folder's size is not what comes back |
| 3 | Lock Bun's cache while projects link to its global store | now, F7 | Clearing it breaks every such project |
| 4 | Look for `chatSessions` in orphaned editor workspaces and say so | now, F7 | The folder looks dead but holds conversations |
| 5 | Warn on Btrfs when a snapshot keeps the space | now, F8 | Otherwise a clean seems to do nothing |
| 6 | Group deleted open files by service, with one restart action each | now, F4 | The fix is a restart, and Hearth can already do it |
| 7 | Do not count `node_modules` hard-linked to a store as free space | now, F6 | Most tools overstate it |
| 8 | Suggest `pnpm import` or a shared store when many projects repeat the same packages | later | Advice about a workflow, not a clean |
| 9 | Duplicate files in Downloads by hash | later | In the spec's later list; needs its own review screen |
| 10 | Podman, containerd and VM images | later | In the spec's later list |
| 11 | Compress old logs instead of deleting them | later | Changes files other programs own |
| 12 | Clean a list of folders the owner types | never | Turns a checked catalog into `rm -rf` with a button |
| 13 | Clean by schedule without a preview | never | Breaks the rule that nothing permanent runs unattended |
| 14 | Send sizes anywhere to compare with other people | never | Hearth is local only |
