ALTER TABLE subsite_groups
    ADD COLUMN IF NOT EXISTS markup_override NUMERIC(12,6) NULL;

COMMENT ON COLUMN subsite_groups.markup_override IS '单组加价率，为空时沿用分站默认加价率';
COMMENT ON COLUMN subsite_groups.purchase_multiplier IS 'Deprecated: 仅为兼容保留，进货下限由 groups 决定';
