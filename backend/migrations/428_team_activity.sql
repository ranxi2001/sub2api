-- Allow-listed, non-secret operation metadata is written in the business tx.
-- Keep numeric object IDs after a soft deletion for historical attribution.
CREATE TABLE IF NOT EXISTS team_activity (
    id bigserial PRIMARY KEY,
    team_id bigint NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    actor_user_id bigint NOT NULL,
    action varchar(40) NOT NULL,
    target_user_id bigint,
    object_id bigint,
    details jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_team_activity_time ON team_activity(team_id, id DESC);
