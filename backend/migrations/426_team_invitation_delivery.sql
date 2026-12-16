-- The clear-text invitation exists only in the HTTP response and the in-memory
-- queue. A job left queued after restart is shown as unconfirmed, never resent.
ALTER TABLE team_invitations DROP CONSTRAINT IF EXISTS team_invitations_delivery_status_check;
ALTER TABLE team_invitations ADD CONSTRAINT team_invitations_delivery_status_check
    CHECK (delivery_status IN ('not_requested','unavailable','queued','submitted','failed','limited'));
CREATE INDEX IF NOT EXISTS idx_team_invites_mail_rate
    ON team_invitations (inviter_user_id, created_at DESC) WHERE delivery_status <> 'not_requested';
