ALTER TABLE qq_bot_moderation_incidents ADD COLUMN IF NOT EXISTS actor_id BIGINT;
ALTER TABLE qq_bot_moderation_operations
    DROP CONSTRAINT IF EXISTS qq_bot_moderation_operations_kind_check;
ALTER TABLE qq_bot_moderation_operations
    ADD CONSTRAINT qq_bot_moderation_operations_kind_check CHECK (kind IN ('mute','recall','notice','unmute'));
