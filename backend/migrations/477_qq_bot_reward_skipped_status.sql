-- Allow the 'skipped' status on qq_bot_reward_codes so activity rewards whose
-- coupon issuance hits a per-user/template limit can be recorded as skipped
-- instead of rolling back the whole activity transaction.
-- The status-related CHECK constraints created by 357 are unnamed in the
-- original migration, so they are dropped by definition match and re-added
-- with explicit names; the source check (final form from 376) is replaced
-- by name.
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'qq_bot_reward_codes'::regclass
          AND contype = 'c'
          AND conname <> 'qq_bot_reward_codes_source_check'
          AND pg_get_constraintdef(oid) LIKE '%status%'
    LOOP
        EXECUTE format('ALTER TABLE qq_bot_reward_codes DROP CONSTRAINT %I', c.conname);
    END LOOP;
END $$;

ALTER TABLE qq_bot_reward_codes
    ADD CONSTRAINT qq_bot_reward_codes_status_check
    CHECK (status IN ('unused', 'disabled', 'pending', 'fulfilled', 'skipped'));

ALTER TABLE qq_bot_reward_codes
    ADD CONSTRAINT qq_bot_reward_codes_status_user_check
    CHECK ((status IN ('unused', 'disabled') AND user_id IS NULL AND redeemed_at IS NULL)
        OR (status IN ('pending', 'fulfilled', 'skipped') AND user_id IS NOT NULL AND redeemed_at IS NOT NULL));

ALTER TABLE qq_bot_reward_codes DROP CONSTRAINT IF EXISTS qq_bot_reward_codes_source_check;
ALTER TABLE qq_bot_reward_codes
    ADD CONSTRAINT qq_bot_reward_codes_source_check CHECK (
        (source_kind = 'code' AND source_key IS NULL AND code_hash IS NOT NULL)
        OR (source_kind IN ('growth', 'streak', 'ranking', 'checkin', 'invite', 'lottery')
            AND source_key IS NOT NULL AND code_hash IS NULL
            AND status IN ('pending', 'fulfilled', 'skipped'))
    );
