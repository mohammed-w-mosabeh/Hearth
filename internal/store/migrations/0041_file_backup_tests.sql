-- What the tests of the user's backups found (docs/specs/plus.md C4). A test
-- that could not run is kept as such.
CREATE TABLE file_backup_tests (
    id      INTEGER PRIMARY KEY,
    backup  TEXT    NOT NULL REFERENCES file_backups(id) ON DELETE CASCADE,
    kind    TEXT    NOT NULL CHECK (kind IN ('structure', 'data', 'sample', 'rehearsal')),
    started INTEGER NOT NULL, -- unix milliseconds
    result  TEXT    NOT NULL CHECK (result IN ('ok', 'failed', 'not_run')),
    data    TEXT    NOT NULL -- JSON, see internal/filebackup Test
) STRICT;
CREATE INDEX file_backup_tests_by_backup ON file_backup_tests (backup, started);
