ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS subsite_distributable BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS subsite_min_rate_multiplier NUMERIC(12,6) NULL;

COMMENT ON COLUMN groups.subsite_min_rate_multiplier IS '分站进货下限，非正或为空时沿用分组 rate_multiplier';
