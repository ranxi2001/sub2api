ALTER TABLE subsites
    ADD COLUMN IF NOT EXISTS markup_rate NUMERIC(12,6) NOT NULL DEFAULT 0 CHECK (markup_rate >= 0);

COMMENT ON COLUMN subsites.markup_rate IS '分站默认加价率，0.2 表示加价 20%';
