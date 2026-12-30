-- Backups of the user's files (docs/specs/plus.md C4, SECURITY S33). The
-- password of a repository and the keys of a cloud are never here: they are
-- in backup-keys.json, mode 0600.
CREATE TABLE file_backups (
    id         TEXT PRIMARY KEY,
    spec       TEXT    NOT NULL,           -- JSON, see internal/filebackup Plan
    host       TEXT    NOT NULL,           -- marks its runs in the repository
    made_at    INTEGER NOT NULL,           -- unix milliseconds
    ready_at   INTEGER NOT NULL DEFAULT 0, -- when the repository was made or opened
    kit_at     INTEGER NOT NULL DEFAULT 0, -- when part of the password was typed back
    kit_where  TEXT    NOT NULL DEFAULT '' CHECK (kit_where IN ('', 'paper', 'elsewhere', 'here')),
    cleared_at INTEGER NOT NULL DEFAULT 0  -- unusual runs before this were looked at
) STRICT;

CREATE TABLE file_backup_runs (
    id      INTEGER PRIMARY KEY,
    backup  TEXT    NOT NULL REFERENCES file_backups(id) ON DELETE CASCADE,
    started INTEGER NOT NULL,
    result  TEXT    NOT NULL CHECK (result IN ('ok', 'partial', 'failed')),
    data    TEXT    NOT NULL -- JSON, see internal/filebackup Run
) STRICT;
CREATE INDEX file_backup_runs_by_backup ON file_backup_runs (backup, started);
