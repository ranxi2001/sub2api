ALTER TABLE qq_bot_moderation_members
 ADD COLUMN IF NOT EXISTS first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 ADD COLUMN IF NOT EXISTS message_count INTEGER NOT NULL DEFAULT 0;

UPDATE qq_bot_moderation_members m SET first_seen_at=COALESCE(e.first_seen,NOW()), message_count=COALESCE(e.message_count,0)
FROM (
 SELECT app_id,sandbox,group_id,member_id,MIN(sent_at) AS first_seen,COUNT(*)::INTEGER AS message_count
 FROM qq_bot_moderation_events GROUP BY app_id,sandbox,group_id,member_id
) e
WHERE e.app_id=m.app_id AND e.sandbox=m.sandbox AND e.group_id=m.group_id AND e.member_id=m.member_id;

ALTER TABLE qq_bot_moderation_operations
 DROP CONSTRAINT IF EXISTS qq_bot_moderation_operations_kind_check;
ALTER TABLE qq_bot_moderation_operations
 ADD CONSTRAINT qq_bot_moderation_operations_kind_check CHECK (kind IN ('mute','recall','notice'));
