-- Independent ledger: do not issue redeem codes or change paid recharge totals.
CREATE TABLE balance_gifts (
    id BIGSERIAL PRIMARY KEY,
    batch_id UUID NOT NULL,
    user_id BIGINT NOT NULL REFERENCES users(id),
    actor_id BIGINT NOT NULL,
    label TEXT NOT NULL CHECK (length(btrim(label)) BETWEEN 1 AND 100),
    kind TEXT NOT NULL CHECK (kind IN ('compensation','gift')),
    amount NUMERIC(20,8) NOT NULL CHECK (amount > 0 AND amount < 'Infinity'::numeric),
    hours INTEGER NOT NULL CHECK (hours BETWEEN 0 AND 87600),
    issued_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ,
    before_grant NUMERIC(20,8) NOT NULL,
    after_grant NUMERIC(20,8) NOT NULL,
    spent NUMERIC(28,8),
    reclaimed NUMERIC(20,8),
    before_close NUMERIC(20,8),
    after_close NUMERIC(20,8),
    closed_at TIMESTAMPTZ,
    cache_dirty BOOLEAN NOT NULL DEFAULT TRUE,
    UNIQUE(batch_id, user_id),
    UNIQUE(user_id, label),
    CHECK (after_grant = before_grant + amount),
    CHECK ((hours=0 AND expires_at IS NULL) OR
           (hours>0 AND expires_at IS NOT NULL AND expires_at=issued_at+hours*interval '1 hour')),
    CHECK ((closed_at IS NULL AND spent IS NULL AND reclaimed IS NULL AND before_close IS NULL AND after_close IS NULL)
       OR (closed_at IS NOT NULL AND expires_at IS NOT NULL AND closed_at>=expires_at
           AND spent IS NOT NULL AND spent>=0 AND reclaimed IS NOT NULL
           AND reclaimed=greatest(0,amount-spent) AND before_close IS NOT NULL AND after_close IS NOT NULL
           AND after_close=before_close-reclaimed))
);
CREATE UNIQUE INDEX one_timed_gift ON balance_gifts(user_id)
 WHERE expires_at IS NOT NULL AND closed_at IS NULL;
CREATE INDEX balance_gifts_due ON balance_gifts(expires_at) WHERE closed_at IS NULL AND expires_at IS NOT NULL;
CREATE INDEX balance_gifts_dirty ON balance_gifts(id) WHERE cache_dirty;
