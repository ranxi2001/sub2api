-- A NULL reservation means there is no proven upper bound. This includes
-- in-flight leases from older binaries. Age never authorizes a release.
ALTER TABLE personal_transfer_leases
    ADD COLUMN IF NOT EXISTS funding_state TEXT NOT NULL DEFAULT 'legacy'
        CHECK (funding_state IN ('legacy', 'active', 'bounded', 'review')),
    ADD COLUMN IF NOT EXISTS reserved_amount NUMERIC(20,8)
        CHECK (reserved_amount >= 0 AND reserved_amount < 'Infinity'::numeric),
    ADD CONSTRAINT personal_transfer_bound
        CHECK ((funding_state = 'bounded') = (reserved_amount IS NOT NULL));

-- Short-lived admission priority, only after an explicit, verified deposit.
-- No amount, credentials or instruction to execute a transfer lives here.
CREATE TABLE team_deposit_windows (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token UUID NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
