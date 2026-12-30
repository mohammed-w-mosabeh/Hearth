-- What waits for an unmetered network (docs/specs/hissa-tabib.md section 7,
-- Phase 8). ref is empty for a source that waits as a whole; for Docker it
-- is one download the user asked for, and request holds what they approved.

CREATE TABLE hissa_deferred (
    id          INTEGER PRIMARY KEY,
    source      TEXT    NOT NULL CHECK (source IN ('apt', 'snap', 'software', 'flatpak', 'docker', 'sayl')),
    ref         TEXT    NOT NULL DEFAULT '' CHECK (length(ref) <= 512),
    state       TEXT    NOT NULL CHECK (state IN ('waiting', 'running', 'released', 'failed', 'cancelled')),
    network_id  INTEGER REFERENCES hissa_networks (id) ON DELETE SET NULL,
    request     TEXT    NOT NULL DEFAULT '{}',     -- JSON
    error       TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,                  -- ISO 8601, UTC
    released_at TEXT    NOT NULL DEFAULT ''
) STRICT;
CREATE UNIQUE INDEX hissa_deferred_waiting ON hissa_deferred (source, ref) WHERE state IN ('waiting', 'running');

-- Choices of the module that belong to no network.
CREATE TABLE hissa_options (
    key   TEXT PRIMARY KEY CHECK (key IN ('flatpak_after')),
    value TEXT NOT NULL
) STRICT, WITHOUT ROWID;
