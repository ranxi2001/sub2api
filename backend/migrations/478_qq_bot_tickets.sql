CREATE TABLE IF NOT EXISTS qq_bot_pending_tickets (
    app_id TEXT NOT NULL, group_id TEXT NOT NULL, member_id TEXT NOT NULL,
    user_id BIGINT NOT NULL, expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id,group_id,member_id)
);
CREATE INDEX IF NOT EXISTS qq_bot_pending_tickets_expiry ON qq_bot_pending_tickets(expires_at);
ALTER TABLE qq_bot_message_references ADD COLUMN IF NOT EXISTS ticket_id BIGINT NOT NULL DEFAULT 0;
CREATE TABLE IF NOT EXISTS qq_bot_ticket_replies (
    app_id TEXT NOT NULL, group_id TEXT NOT NULL, ticket_id BIGINT NOT NULL,
    message_id BIGINT NOT NULL, PRIMARY KEY(app_id,group_id,ticket_id,message_id)
);
