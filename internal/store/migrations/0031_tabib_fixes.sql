-- Tabib's fixes (docs/specs/hissa-tabib.md, Phase 7): a copy of what
-- hearth-fixd's ListFixes said last, so the page can show the history
-- while the helper is away. The restore points under
-- /var/lib/hearth/tabib/restore are the truth; nothing is undone from here.
CREATE TABLE tabib_fixes (
    id             INTEGER PRIMARY KEY,          -- the restore point's number
    recipe_id      TEXT    NOT NULL,
    recipe_version INTEGER NOT NULL,
    state          TEXT    NOT NULL CHECK (state IN ('applying', 'trial', 'applied', 'verified', 'reverted', 'reverting', 'failed')),
    applied_at     TEXT    NOT NULL,             -- ISO 8601
    fix            TEXT    NOT NULL CHECK (json_valid(fix)) -- the whole entry
) STRICT;
