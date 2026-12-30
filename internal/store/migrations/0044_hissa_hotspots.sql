-- Whether a network is a phone's hotspot (docs/specs/hissa-tabib.md, Phase
-- 10): why Hearth thinks so, until the user has answered; then the answer.
ALTER TABLE hissa_networks ADD COLUMN hotspot TEXT NOT NULL DEFAULT ''
    CHECK (hotspot IN ('', 'iphone', 'usb', 'phone', 'yes', 'no'));
