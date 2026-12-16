-- Cumulative quotas remain the default. A monthly quota rolls on the first
-- settlement after 00:00 UTC on the first day. Reads must use the same period.
ALTER TABLE team_members
    ADD COLUMN IF NOT EXISTS quota_period text NOT NULL DEFAULT 'lifetime' CHECK (quota_period IN ('lifetime', 'monthly')),
    ADD COLUMN IF NOT EXISTS quota_month_start timestamptz NOT NULL DEFAULT (date_trunc('month', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),
    ADD COLUMN IF NOT EXISTS allowed_group_ids bigint[] NOT NULL DEFAULT '{}';

CREATE OR REPLACE FUNCTION team_current_month() RETURNS timestamptz LANGUAGE sql STABLE AS $$
    SELECT date_trunc('month', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'
$$;

CREATE OR REPLACE FUNCTION team_quota_used(period_name text, month_start timestamptz, used numeric)
RETURNS numeric LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN period_name = 'monthly' AND month_start < team_current_month() THEN 0 ELSE used END
$$;

ALTER TABLE team_invitations
    ADD COLUMN IF NOT EXISTS quota_limit numeric(20,8) NOT NULL DEFAULT 0 CHECK (quota_limit >= 0),
    ADD COLUMN IF NOT EXISTS quota_period text NOT NULL DEFAULT 'lifetime' CHECK (quota_period IN ('lifetime', 'monthly')),
    ADD COLUMN IF NOT EXISTS allowed_group_ids bigint[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS delivery_status text NOT NULL DEFAULT 'not_requested'
        CHECK (delivery_status IN ('not_requested','unavailable','submitted','failed'));

-- A shared link can be used by many people. Each person gets one membership
-- per link, even after leaving. The old accepted_by field tracks only the last.
CREATE TABLE IF NOT EXISTS team_invitation_acceptances (
    invitation_id bigint NOT NULL REFERENCES team_invitations(id) ON DELETE CASCADE,
    user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    member_id bigint REFERENCES team_members(id) ON DELETE SET NULL,
    accepted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(invitation_id, user_id)
);
INSERT INTO team_invitation_acceptances (invitation_id, user_id, accepted_at)
SELECT id, accepted_by, accepted_at FROM team_invitations WHERE accepted_by IS NOT NULL AND accepted_at IS NOT NULL
ON CONFLICT DO NOTHING;
