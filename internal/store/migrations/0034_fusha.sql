-- Fusha, the disk space module (docs/specs/fusha.md section 10). The folder
-- tree stays in the snapshot file; these tables hold what the UI lists and
-- what the history needs. A target is a path with its device, inode and
-- time of creation (born, 0 if unknown): a path alone can be swapped, and an
-- inode number can be given to a new file.

CREATE TABLE fusha_scans (
    id            INTEGER PRIMARY KEY,
    scope         TEXT    NOT NULL CHECK (scope IN ('user', 'system')),
    root_path     TEXT    NOT NULL,
    root_dev      INTEGER NOT NULL DEFAULT 0,
    started_at    TEXT    NOT NULL,            -- ISO 8601, UTC
    finished_at   TEXT    NOT NULL DEFAULT '',
    status        TEXT    NOT NULL CHECK (status IN ('running', 'done', 'cancelled', 'failed')),
    files         INTEGER NOT NULL DEFAULT 0,
    dirs          INTEGER NOT NULL DEFAULT 0,
    bytes_alloc   INTEGER NOT NULL DEFAULT 0,
    errors        INTEGER NOT NULL DEFAULT 0,  -- unreadable folders, counted not listed
    df_used       INTEGER NOT NULL DEFAULT 0,  -- statfs at the end, for the gap bar
    df_reserved   INTEGER NOT NULL DEFAULT 0,  -- blocks only root may use
    ghost_bytes   INTEGER NOT NULL DEFAULT 0,  -- deleted, still open
    snapshots     INTEGER NOT NULL DEFAULT 0,  -- 1: Btrfs snapshots are kept there
    snapshot_file TEXT    NOT NULL DEFAULT ''  -- a name in the fusha folder
) STRICT;

CREATE TABLE fusha_projects (
    id              INTEGER PRIMARY KEY,
    root_path       TEXT    NOT NULL,
    root_dev        INTEGER NOT NULL,
    root_ino        INTEGER NOT NULL,
    types           TEXT    NOT NULL,           -- JSON array
    source_bytes    INTEGER NOT NULL,
    artifact_bytes  INTEGER NOT NULL,
    last_commit_at  TEXT    NOT NULL DEFAULT '',
    last_source_at  TEXT    NOT NULL DEFAULT '',
    last_running_at TEXT    NOT NULL DEFAULT '',
    git             TEXT    NOT NULL DEFAULT 'none' CHECK (git IN ('none', 'clean', 'dirty')),
    scan_id         INTEGER NOT NULL DEFAULT 0, -- the last scan that saw it
    UNIQUE (root_dev, root_ino)
) STRICT;

CREATE TABLE fusha_findings (
    id            INTEGER PRIMARY KEY,
    scan_id       INTEGER REFERENCES fusha_scans (id) ON DELETE CASCADE,
    category      TEXT    NOT NULL,
    catalog_id    TEXT    NOT NULL DEFAULT '',
    project_id    INTEGER REFERENCES fusha_projects (id) ON DELETE SET NULL,
    title         TEXT    NOT NULL,
    target_kind   TEXT    NOT NULL CHECK (target_kind IN ('path', 'command', 'docker', 'broker')),
    path          TEXT    NOT NULL DEFAULT '',
    dev           INTEGER NOT NULL DEFAULT 0,
    ino           INTEGER NOT NULL DEFAULT 0,
    born          INTEGER NOT NULL DEFAULT 0,
    owner_uid     INTEGER NOT NULL DEFAULT 0,
    bytes         INTEGER NOT NULL,
    bytes_shared  INTEGER NOT NULL DEFAULT 0,
    label         TEXT    NOT NULL CHECK (label IN ('rebuild', 'redownload', 'restorable', 'permanent')),
    confidence    TEXT    NOT NULL CHECK (confidence IN ('exact', 'heuristic')),
    in_use_by     TEXT    NOT NULL DEFAULT '',
    last_activity TEXT    NOT NULL DEFAULT '',
    reason        TEXT    NOT NULL,             -- a code the UI has words for
    restore_hint  TEXT    NOT NULL DEFAULT '',
    preselect     INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX fusha_findings_scan ON fusha_findings (scan_id, category);

CREATE TABLE fusha_plans (
    id               INTEGER PRIMARY KEY,
    created_at       TEXT    NOT NULL,
    plan_hash        TEXT    NOT NULL,          -- sha256 of the ordered steps
    mode             TEXT    NOT NULL CHECK (mode IN ('hold', 'emergency')),
    status           TEXT    NOT NULL CHECK (status IN ('previewed', 'running', 'done', 'failed', 'expired')),
    bytes_now        INTEGER NOT NULL,
    bytes_after_hold INTEGER NOT NULL,
    origin           TEXT    NOT NULL CHECK (origin IN ('ui', 'automation', 'cli'))
) STRICT;

CREATE TABLE fusha_ops (
    id         INTEGER PRIMARY KEY,
    plan_id    INTEGER NOT NULL REFERENCES fusha_plans (id) ON DELETE CASCADE,
    step       INTEGER NOT NULL,
    finding_id INTEGER REFERENCES fusha_findings (id) ON DELETE SET NULL,
    title      TEXT    NOT NULL,
    label      TEXT    NOT NULL,
    method     TEXT    NOT NULL,                -- hold, delete, command:<id>, broker:<name>, docker:<name>
    path       TEXT    NOT NULL DEFAULT '',
    dev        INTEGER NOT NULL DEFAULT 0,
    ino        INTEGER NOT NULL DEFAULT 0,
    born       INTEGER NOT NULL DEFAULT 0,
    bytes      INTEGER NOT NULL,
    project    TEXT    NOT NULL DEFAULT '',     -- the folder of the project it belongs to
    known      INTEGER NOT NULL DEFAULT 0,      -- 1: the catalog or a project marker names it exactly
    trash_path TEXT    NOT NULL DEFAULT '',     -- where the held item is now
    hold_until TEXT    NOT NULL DEFAULT '',
    status     TEXT    NOT NULL CHECK (status IN ('pending', 'done', 'skipped', 'failed', 'restored', 'expired')),
    error      TEXT    NOT NULL DEFAULT '',
    UNIQUE (plan_id, step)
) STRICT;
CREATE INDEX fusha_ops_hold ON fusha_ops (status, hold_until);

CREATE TABLE fusha_keep (
    id         INTEGER PRIMARY KEY,
    path       TEXT    NOT NULL,
    dev        INTEGER NOT NULL,
    ino        INTEGER NOT NULL,
    created_at TEXT    NOT NULL,
    UNIQUE (dev, ino)
) STRICT;

CREATE TABLE fusha_growth (
    day      TEXT    NOT NULL,                  -- YYYY-MM-DD, local time
    mount    TEXT    NOT NULL,
    category TEXT    NOT NULL,
    bytes    INTEGER NOT NULL,
    PRIMARY KEY (day, mount, category)
) STRICT, WITHOUT ROWID;
