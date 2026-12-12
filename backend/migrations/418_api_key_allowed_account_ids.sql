-- Keep the selected IDs even when an account is deleted: an empty list means unrestricted.
ALTER TABLE api_keys
    ADD COLUMN IF NOT EXISTS allowed_account_ids JSONB NOT NULL DEFAULT '[]'::jsonb
    CHECK (jsonb_typeof(allowed_account_ids) = 'array');

COMMENT ON COLUMN api_keys.allowed_account_ids IS
    'Administrator-managed upstream account IDs; empty uses normal scheduling';
