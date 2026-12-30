-- Tabib's guided probes (docs/specs/hissa-tabib.md, Phase 6): one row per
-- try. They have their own table because each is started alone, by the
-- user, and not as part of a run. Pictures and recordings are never
-- stored.
CREATE TABLE tabib_guided (
    id        INTEGER PRIMARY KEY,
    probe_key TEXT    NOT NULL,
    kernel    TEXT    NOT NULL,
    status    TEXT    NOT NULL CHECK (status IN ('pass', 'fail', 'partial', 'skipped', 'needs_user')),
    evidence  TEXT    NOT NULL CHECK (json_valid(evidence)),
    at        TEXT    NOT NULL                   -- ISO 8601
) STRICT;

CREATE INDEX tabib_guided_probe ON tabib_guided (probe_key, id);
