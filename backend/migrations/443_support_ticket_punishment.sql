-- Progressive punishment ladder for support ticket abuse: users accumulate
-- violations when the message-length / pending-message limits block a write;
-- hitting the configured limit in the rolling window triggers stage 1
-- (temporary ban, users.support_ticket_temp_banned_until) and a later
-- trigger escalates to the permanent support_ticket_banned flag.
-- Rollback: DROP TABLE IF EXISTS support_ticket_penalty_events;
--           DROP TABLE IF EXISTS support_ticket_violations;
--           ALTER TABLE users DROP COLUMN IF EXISTS support_ticket_penalty_stage;
--           ALTER TABLE users DROP COLUMN IF EXISTS support_ticket_temp_banned_until;
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS support_ticket_temp_banned_until TIMESTAMPTZ;
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS support_ticket_penalty_stage INT NOT NULL DEFAULT 0;

COMMENT ON COLUMN users.support_ticket_temp_banned_until IS 'Stage-1 ticket punishment: writes are blocked until this time; NULL or past means inactive.';
COMMENT ON COLUMN users.support_ticket_penalty_stage IS 'Ticket punishment ladder stage reached: 0 none, 1 temporary ban served, >=2 permanent ban.';

CREATE TABLE IF NOT EXISTS support_ticket_violations (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT NOT NULL,
    kind       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_support_ticket_violations_user_created
    ON support_ticket_violations (user_id, created_at);

CREATE TABLE IF NOT EXISTS support_ticket_penalty_events (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT NOT NULL,
    kind       TEXT NOT NULL,
    stage      INT NOT NULL DEFAULT 0,
    reason     TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_support_ticket_penalty_events_user_id
    ON support_ticket_penalty_events (user_id, id DESC);
