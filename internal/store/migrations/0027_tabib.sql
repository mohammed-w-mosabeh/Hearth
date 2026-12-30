-- Tabib's diagnosis (docs/specs/hissa-tabib.md section 7, Phase 3).
-- hearthd writes these from hearth-fixd's GetMachine and RunProbe replies;
-- the helper never writes here. Adjustments to the spec's DDL (spec
-- section 11): STRICT tables like the rest of hearth.db; tabib_machines
-- also keeps the whole fingerprint, so the Machine card can show it while
-- the helper is away.

CREATE TABLE tabib_machines (
    id              INTEGER PRIMARY KEY,
    machine_hash    TEXT    NOT NULL UNIQUE,     -- salted hash, never a serial number
    sys_vendor      TEXT    NOT NULL DEFAULT '',
    product_name    TEXT    NOT NULL DEFAULT '',
    product_version TEXT    NOT NULL DEFAULT '',
    board_name      TEXT    NOT NULL DEFAULT '',
    bios_version    TEXT    NOT NULL DEFAULT '',
    cpu             TEXT    NOT NULL DEFAULT '',
    gpus            TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(gpus)),
    fingerprint     TEXT    NOT NULL CHECK (json_valid(fingerprint)), -- GetMachine's result
    captured_at     TEXT    NOT NULL             -- ISO 8601
) STRICT;

CREATE TABLE tabib_runs (
    id          INTEGER PRIMARY KEY,
    machine_id  INTEGER NOT NULL REFERENCES tabib_machines (id),
    kernel      TEXT    NOT NULL,
    started_at  TEXT    NOT NULL,
    finished_at TEXT                             -- NULL: running, or interrupted
) STRICT;

CREATE TABLE tabib_results (
    run_id    INTEGER NOT NULL REFERENCES tabib_runs (id) ON DELETE CASCADE,
    probe_key TEXT    NOT NULL,
    status    TEXT    NOT NULL CHECK (status IN ('pass', 'fail', 'partial', 'skipped', 'needs_user')),
    evidence  TEXT    NOT NULL CHECK (json_valid(evidence)),
    log_ref   TEXT,                              -- where the log lines came from
    PRIMARY KEY (run_id, probe_key)
) STRICT, WITHOUT ROWID;
