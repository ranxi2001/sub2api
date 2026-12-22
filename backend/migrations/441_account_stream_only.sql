-- Add account-level streaming-only admission policy.
-- Rollback: ALTER TABLE accounts DROP COLUMN IF EXISTS stream_only;
ALTER TABLE accounts
    ADD COLUMN IF NOT EXISTS stream_only BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN accounts.stream_only IS 'Whether this account only accepts streaming requests; non-streaming selection skips it.';
