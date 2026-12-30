-- Flatpak permissions (docs/specs/plus.md C5): what each app asked for when it
-- was last seen, so that an update that adds a right is noticed, and every
-- change Hearth made, so that it can be undone.
CREATE TABLE flatpak_rights (
    app    TEXT PRIMARY KEY, -- installation/app
    rights TEXT NOT NULL,    -- JSON, the app's own rights
    gained TEXT NOT NULL,    -- JSON, those an update added and nobody looked at
    at     INTEGER NOT NULL  -- unix milliseconds
) STRICT;
CREATE TABLE flatpak_changes (
    id     INTEGER PRIMARY KEY,
    app    TEXT    NOT NULL, -- the app's ID
    at     INTEGER NOT NULL, -- unix milliseconds
    what   TEXT    NOT NULL, -- JSON: what was asked for
    steps  TEXT    NOT NULL, -- JSON: what was there before and after
    undone INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX flatpak_changes_by_app ON flatpak_changes (app, id);
