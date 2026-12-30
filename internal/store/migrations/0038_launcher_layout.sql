-- Arranging the Launcher (docs/specs/plus.md C8, R3). Pages and groups are
-- the setting launcher.layout; a service names its group in grp.
ALTER TABLE homepage_tiles ADD COLUMN size TEXT NOT NULL DEFAULT '' CHECK (size IN ('', 'icon', 'compact', 'card')); -- '' is the page's size
ALTER TABLE homepage_tiles ADD COLUMN favourite INTEGER NOT NULL DEFAULT 0 CHECK (favourite IN (0, 1)); -- shown on Home
ALTER TABLE homepage_tiles ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0 CHECK (hidden IN (0, 1));       -- only the search finds it
ALTER TABLE homepage_tiles ADD COLUMN opens INTEGER NOT NULL DEFAULT 0;     -- for "most used"; never leaves this machine
ALTER TABLE homepage_tiles ADD COLUMN opened_at INTEGER NOT NULL DEFAULT 0; -- unix milliseconds

-- The picture behind the Launcher, made anew by hearthd from the upload.
CREATE TABLE launcher_background (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    sha  TEXT NOT NULL,
    data BLOB NOT NULL -- JPEG
) STRICT;
