-- Networks where Hissa counts and applies the profile although they are not
-- metered (docs/specs/hissa-tabib.md, Phase 10): policy "watch". A column of
-- its own, because a new CHECK on metered_policy needs a new table, and
-- dropping the old one would delete the usage that refers to it.
ALTER TABLE hissa_networks ADD COLUMN watched INTEGER NOT NULL DEFAULT 0
    CHECK (watched IN (0, 1));
