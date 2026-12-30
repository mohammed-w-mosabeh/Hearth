-- Live cards and quiet suggestions (docs/specs/plus.md C8, R4). A key is
-- never here: it is in launcher-keys.json (SECURITY S28).
ALTER TABLE homepage_tiles ADD COLUMN card TEXT NOT NULL DEFAULT ''; -- JSON, see internal/homepage Card; '' for none

-- Containers the Launcher has seen: a name that is not here is new, and is
-- suggested once.
CREATE TABLE launcher_seen (
    container TEXT PRIMARY KEY,
    seen_at   INTEGER NOT NULL -- unix milliseconds
) STRICT;
