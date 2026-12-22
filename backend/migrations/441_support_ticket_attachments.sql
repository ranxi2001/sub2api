-- Support ticket image attachments (#1418): image files live on local disk
-- under a configured root; this table holds the metadata and the binding to a
-- ticket message. A row starts unbound (ticket_id/message_id NULL) at upload
-- time and is bound when the message carrying it is posted.
CREATE TABLE IF NOT EXISTS support_ticket_attachments (
    id BIGSERIAL PRIMARY KEY,
    ticket_id BIGINT REFERENCES support_tickets(id) ON DELETE CASCADE,
    message_id BIGINT REFERENCES support_ticket_messages(id) ON DELETE CASCADE,
    uploader_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    -- Original client file name, display metadata only; the on-disk name is generated.
    file_name VARCHAR(255) NOT NULL DEFAULT '',
    content_type VARCHAR(64) NOT NULL,
    size_bytes BIGINT NOT NULL CHECK (size_bytes > 0),
    -- Path relative to the configured attachments root.
    storage_path VARCHAR(512) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_support_ticket_attachments_message
    ON support_ticket_attachments (message_id);
CREATE INDEX IF NOT EXISTS idx_support_ticket_attachments_ticket
    ON support_ticket_attachments (ticket_id);
-- Rate and quota counts scan one uploader's recent rows.
CREATE INDEX IF NOT EXISTS idx_support_ticket_attachments_uploader_time
    ON support_ticket_attachments (uploader_user_id, created_at);
