ALTER TABLE suppliers ADD COLUMN IF NOT EXISTS source VARCHAR(16) NOT NULL DEFAULT 'admin';
ALTER TABLE suppliers ADD COLUMN IF NOT EXISTS default_settlement_rate DOUBLE PRECISION NULL
    CHECK (default_settlement_rate >= 0);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_rate_override BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE accounts SET supplier_rate_override = TRUE
WHERE supplier_id IS NOT NULL AND supplier_review_status = 'approved';

INSERT INTO settings (key, value) VALUES
    ('supplier_invite_token', gen_random_uuid()::text),
    ('supplier_auto_bind_rules', '[]'),
    ('supplier_auto_bind_overrides', '{}')
ON CONFLICT (key) DO NOTHING;
