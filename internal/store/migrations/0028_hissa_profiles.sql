-- Hissa's profiles and rules (docs/specs/hissa-tabib.md section 7, Phase
-- 4). hearth.db is the source: hearthd sends each network's profile to
-- hearth-netd, which keeps a copy to enforce before hearthd runs. The caps
-- and the throttle rate are used from Phase 5 on.

CREATE TABLE hissa_profiles (
    id             INTEGER PRIMARY KEY,
    name           TEXT    NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 64),
    default_action TEXT    NOT NULL CHECK (default_action IN ('allow', 'block')),
    fail_mode      TEXT    NOT NULL DEFAULT 'open' CHECK (fail_mode IN ('open', 'closed')),
    defer_updates  INTEGER NOT NULL DEFAULT 1 CHECK (defer_updates IN (0, 1))
) STRICT;

CREATE TABLE hissa_rules (
    profile_id     INTEGER NOT NULL REFERENCES hissa_profiles (id) ON DELETE CASCADE,
    app_id         INTEGER NOT NULL REFERENCES hissa_apps (id) ON DELETE CASCADE,
    action         TEXT    NOT NULL CHECK (action IN ('allow', 'block', 'throttle')),
    rate_kbps      INTEGER CHECK (rate_kbps > 0),
    cap_session_mb INTEGER CHECK (cap_session_mb > 0),
    cap_day_mb     INTEGER CHECK (cap_day_mb > 0),
    cap_cycle_mb   INTEGER CHECK (cap_cycle_mb > 0),
    PRIMARY KEY (profile_id, app_id),
    CHECK (action <> 'throttle' OR rate_kbps IS NOT NULL)
) STRICT, WITHOUT ROWID;

ALTER TABLE hissa_networks ADD COLUMN profile_id INTEGER REFERENCES hissa_profiles (id) ON DELETE SET NULL;

-- Starting points. No network uses one until the user chooses it.
INSERT INTO hissa_profiles (name, default_action, defer_updates) VALUES
    ('Hotspot strict', 'block', 1),
    ('Travel', 'allow', 1),
    ('Home', 'allow', 0);
