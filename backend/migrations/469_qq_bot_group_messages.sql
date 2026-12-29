CREATE TABLE IF NOT EXISTS qq_bot_group_message_archive (
    id BIGSERIAL PRIMARY KEY,
    app_id TEXT NOT NULL,
    group_openid TEXT NOT NULL,
    message_id TEXT NOT NULL,
    member_openid TEXT NOT NULL,
    member_nickname TEXT NOT NULL,
    content_text VARCHAR(4000) NOT NULL,
    attachments JSONB NOT NULL DEFAULT '[]',
    mentions_bot BOOLEAN NOT NULL,
    event_time TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    recalled_at TIMESTAMPTZ,
    UNIQUE (app_id, group_openid, message_id)
);
CREATE INDEX IF NOT EXISTS qq_bot_archive_time ON qq_bot_group_message_archive(app_id, event_time DESC, id DESC);
CREATE INDEX IF NOT EXISTS qq_bot_archive_group ON qq_bot_group_message_archive(app_id, group_openid, event_time DESC, id DESC);
CREATE INDEX IF NOT EXISTS qq_bot_archive_member ON qq_bot_group_message_archive(app_id, member_openid, event_time DESC, id DESC);
