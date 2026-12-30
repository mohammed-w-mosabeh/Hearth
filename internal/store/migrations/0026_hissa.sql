-- Hissa's meter (docs/specs/hissa-tabib.md section 7, Phase 2). hearthd
-- writes these from hearth-netd's CountersFlush events; the helper never
-- writes here. Adjustments to the spec's DDL (spec section 11): STRICT
-- tables like the rest of hearth.db; networks carry a name, kind 'other'
-- and last_seen_at, and gain profile_id in Phase 4 with hissa_profiles;
-- hissa_session_apps keeps each session's per-app totals, so a flush seen
-- twice (hearthd restarted mid-session) adds only its difference.

CREATE TABLE hissa_networks (
    id              INTEGER PRIMARY KEY,
    nm_uuid         TEXT    NOT NULL UNIQUE,
    name            TEXT    NOT NULL DEFAULT '',
    ssid            TEXT    NOT NULL DEFAULT '',
    bssid           TEXT    NOT NULL DEFAULT '',
    gateway_mac     TEXT    NOT NULL DEFAULT '',
    kind            TEXT    NOT NULL CHECK (kind IN ('wifi', 'ethernet', 'usb-tether', 'mobile', 'other')),
    metered_policy  TEXT    NOT NULL DEFAULT 'auto' CHECK (metered_policy IN ('auto', 'always', 'never')),
    cycle_cap_mb    INTEGER CHECK (cycle_cap_mb > 0),
    cycle_start_day INTEGER CHECK (cycle_start_day BETWEEN 1 AND 31),
    last_seen_at    TEXT    NOT NULL                -- ISO 8601
) STRICT;

CREATE TABLE hissa_apps (
    id            INTEGER PRIMARY KEY,
    app_key       TEXT    NOT NULL UNIQUE,         -- desktop:firefox, flatpak:..., unit:..., docker:..., cmd:..., unknown
    kind          TEXT    NOT NULL CHECK (kind IN ('desktop', 'flatpak', 'snap', 'unit', 'docker', 'cmd', 'unknown')),
    display_name  TEXT    NOT NULL,
    icon          TEXT,
    first_seen_at TEXT    NOT NULL                 -- ISO 8601
) STRICT;

CREATE TABLE hissa_usage (
    day        TEXT    NOT NULL,                   -- YYYY-MM-DD, local time
    network_id INTEGER NOT NULL REFERENCES hissa_networks (id) ON DELETE CASCADE,
    app_id     INTEGER NOT NULL REFERENCES hissa_apps (id) ON DELETE CASCADE,
    bytes_in   INTEGER NOT NULL DEFAULT 0 CHECK (bytes_in >= 0),
    bytes_out  INTEGER NOT NULL DEFAULT 0 CHECK (bytes_out >= 0),
    PRIMARY KEY (day, network_id, app_id)
) STRICT, WITHOUT ROWID;

CREATE TABLE hissa_sessions (
    id          INTEGER PRIMARY KEY,
    network_id  INTEGER NOT NULL REFERENCES hissa_networks (id) ON DELETE CASCADE,
    started_at  TEXT    NOT NULL,
    ended_at    TEXT,
    bytes_total INTEGER NOT NULL DEFAULT 0 CHECK (bytes_total >= 0),
    UNIQUE (network_id, started_at)
) STRICT;
CREATE INDEX hissa_sessions_network ON hissa_sessions (network_id, started_at);

CREATE TABLE hissa_session_apps (
    session_id INTEGER NOT NULL REFERENCES hissa_sessions (id) ON DELETE CASCADE,
    app_id     INTEGER NOT NULL REFERENCES hissa_apps (id) ON DELETE CASCADE,
    bytes_in   INTEGER NOT NULL DEFAULT 0 CHECK (bytes_in >= 0),
    bytes_out  INTEGER NOT NULL DEFAULT 0 CHECK (bytes_out >= 0),
    PRIMARY KEY (session_id, app_id)
) STRICT, WITHOUT ROWID;
