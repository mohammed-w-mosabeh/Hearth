-- Hissa's events (docs/specs/hissa-tabib.md section 7, Phase 5): caps that
-- are near or reached, apps stopped because they have no rule, and metered
-- networks joined. hearth-netd may send an event again after a restart;
-- ident names what happened, so it is stored, and notified, once.
-- 'deferred' and 'released' are used from Phase 8 on.

CREATE TABLE hissa_events (
    id         INTEGER PRIMARY KEY,
    ts         TEXT    NOT NULL,                   -- ISO 8601, UTC
    type       TEXT    NOT NULL CHECK (type IN ('cap_near', 'cap_reached', 'unknown_app', 'network_switch', 'deferred', 'released')),
    app_id     INTEGER REFERENCES hissa_apps (id) ON DELETE CASCADE,
    network_id INTEGER REFERENCES hissa_networks (id) ON DELETE CASCADE,
    ident      TEXT    NOT NULL UNIQUE,
    detail     TEXT    NOT NULL DEFAULT '{}'       -- JSON
) STRICT;
CREATE INDEX hissa_events_ts ON hissa_events (ts);
