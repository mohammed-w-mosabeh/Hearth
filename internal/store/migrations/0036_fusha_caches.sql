-- Which catalog entry a step cleans (spec F7), so that the programs that
-- lock it are looked for again when it runs, and its command is known.

ALTER TABLE fusha_ops ADD COLUMN catalog_id TEXT NOT NULL DEFAULT '';
