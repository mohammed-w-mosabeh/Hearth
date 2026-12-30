-- The Launcher (docs/specs/plus.md C8, R2): a service is a Homepage tile
-- that points to a host, a port and a path, so that a host's address is
-- changed in one place. The old tiles are split by DB.adoptTiles right after
-- the migrations; url is then empty and the address is put together from the
-- parts.
CREATE TABLE launcher_hosts (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE,
    self       INTEGER NOT NULL DEFAULT 0 CHECK (self IN (0, 1)), -- this machine: needs no address
    addresses  TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(addresses)), -- names or IPs, in the order they are tried
    updated_at INTEGER NOT NULL                                   -- unix milliseconds
) STRICT;
CREATE UNIQUE INDEX launcher_hosts_self ON launcher_hosts (self) WHERE self = 1;
INSERT INTO launcher_hosts (name, self, updated_at) VALUES ('This machine', 1, 0);

ALTER TABLE homepage_tiles ADD COLUMN host_id INTEGER REFERENCES launcher_hosts (id);
ALTER TABLE homepage_tiles ADD COLUMN scheme TEXT NOT NULL DEFAULT '';
ALTER TABLE homepage_tiles ADD COLUMN port INTEGER NOT NULL DEFAULT 0 CHECK (port BETWEEN 0 AND 65535); -- 0: none written
ALTER TABLE homepage_tiles ADD COLUMN path TEXT NOT NULL DEFAULT '';          -- with query and fragment
ALTER TABLE homepage_tiles ADD COLUMN self_name TEXT NOT NULL DEFAULT '';     -- on this machine: localhost, app.localhost, ::1; '' is 127.0.0.1
ALTER TABLE homepage_tiles ADD COLUMN more_urls TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(more_urls)); -- whole addresses, tried after the host's
ALTER TABLE homepage_tiles ADD COLUMN alias TEXT NOT NULL DEFAULT '';         -- for /go/ and hearth open
ALTER TABLE homepage_tiles ADD COLUMN tags TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tags));
ALTER TABLE homepage_tiles ADD COLUMN same_tab INTEGER NOT NULL DEFAULT 0 CHECK (same_tab IN (0, 1));
ALTER TABLE homepage_tiles ADD COLUMN pin INTEGER NOT NULL DEFAULT 0 CHECK (pin BETWEEN 0 AND 9); -- the digit that opens it
ALTER TABLE homepage_tiles ADD COLUMN parent_id INTEGER REFERENCES homepage_tiles (id) ON DELETE SET NULL; -- a helper of this app
ALTER TABLE homepage_tiles ADD COLUMN paused INTEGER NOT NULL DEFAULT 0 CHECK (paused IN (0, 1));
ALTER TABLE homepage_tiles ADD COLUMN alert INTEGER NOT NULL DEFAULT 0 CHECK (alert IN (0, 1)); -- checked in the background too
ALTER TABLE homepage_tiles ADD COLUMN check_path TEXT NOT NULL DEFAULT '';    -- '' is the service's own path
ALTER TABLE homepage_tiles ADD COLUMN check_method TEXT NOT NULL DEFAULT '' CHECK (check_method IN ('', 'GET', 'HEAD'));
ALTER TABLE homepage_tiles ADD COLUMN check_codes TEXT NOT NULL DEFAULT '';   -- "200-299,401"; '' is anything below 500
ALTER TABLE homepage_tiles ADD COLUMN check_timeout INTEGER NOT NULL DEFAULT 0 CHECK (check_timeout BETWEEN 0 AND 30); -- seconds; 0 is 5
ALTER TABLE homepage_tiles ADD COLUMN login_down INTEGER NOT NULL DEFAULT 0 CHECK (login_down IN (0, 1)); -- 401 and 403 count as down
ALTER TABLE homepage_tiles ADD COLUMN cert_sha TEXT NOT NULL DEFAULT '';      -- SHA-256 of the certificate the user accepted
CREATE UNIQUE INDEX homepage_tiles_alias ON homepage_tiles (alias) WHERE alias != '';
CREATE UNIQUE INDEX homepage_tiles_pin ON homepage_tiles (pin) WHERE pin != 0;
CREATE INDEX homepage_tiles_host ON homepage_tiles (host_id);

-- The first reports only services whose own alert is on, the second only
-- services with a certificate the user accepted by hand.
INSERT INTO alert_rules (name, metric, target, op, threshold, for_s, severity, enabled, updated_at) VALUES
    ('Service down', 'service.down', '', '>', 0, 0, 'warning', 1, 0),
    ('Certificate changed', 'service.certificate', '', '>', 0, 0, 'warning', 1, 0);
