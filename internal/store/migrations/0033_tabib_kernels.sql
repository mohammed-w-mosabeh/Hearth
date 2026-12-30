-- Tabib's kernel watch (docs/specs/hissa-tabib.md, Phase 9): after the first
-- start of a new kernel, what the automatic checks find that they did not
-- find on the kernel before it.
CREATE TABLE tabib_kernels (
    kernel     TEXT    PRIMARY KEY,              -- the release that was compared
    previous   TEXT    NOT NULL,                 -- '' when there was nothing to compare with
    worse      TEXT    NOT NULL CHECK (json_valid(worse)),
    checked_at TEXT    NOT NULL,                 -- ISO 8601
    dismissed  INTEGER NOT NULL DEFAULT 0 CHECK (dismissed IN (0, 1))
) STRICT;
