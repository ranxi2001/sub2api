CREATE TABLE IF NOT EXISTS weekly_priority (
 id smallint PRIMARY KEY CHECK(id=1),
 state jsonb NOT NULL DEFAULT '{"threshold":75,"enabled":false}',
 actor_id bigint,
 saved_at timestamptz
);
INSERT INTO weekly_priority(id) VALUES(1) ON CONFLICT DO NOTHING;
