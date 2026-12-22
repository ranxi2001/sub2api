-- AI pre-review results for support tickets ("工单 AI 预审"): one current
-- review per ticket, written asynchronously after creation (or on an admin's
-- manual re-review). Admin-only triage aid; never shown to the ticket author
-- and never drives automatic actions.

CREATE TABLE IF NOT EXISTS support_ticket_ai_reviews (
    id BIGSERIAL PRIMARY KEY,
    ticket_id BIGINT NOT NULL UNIQUE REFERENCES support_tickets(id) ON DELETE CASCADE,
    -- pending: queued/running; success: parsed result stored; failed: the
    -- analysis could not be completed (record kept so admins see it ran).
    status VARCHAR(16) NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'success', 'failed')),
    summary TEXT NOT NULL DEFAULT '',
    -- Scores are 0-100 and only set on success.
    urgency_score INTEGER CHECK (urgency_score IS NULL OR urgency_score BETWEEN 0 AND 100),
    authenticity_score INTEGER CHECK (authenticity_score IS NULL OR authenticity_score BETWEEN 0 AND 100),
    relevance_score INTEGER CHECK (relevance_score IS NULL OR relevance_score BETWEEN 0 AND 100),
    injection_risk VARCHAR(8) NOT NULL DEFAULT ''
        CHECK (injection_risk IN ('', 'none', 'low', 'medium', 'high')),
    suggested_category VARCHAR(32) NOT NULL DEFAULT '',
    suggested_priority VARCHAR(8) NOT NULL DEFAULT ''
        CHECK (suggested_priority IN ('', 'low', 'normal', 'high', 'urgent')),
    -- The group + model that produced this review ("" / 0 until one runs).
    model VARCHAR(128) NOT NULL DEFAULT '',
    group_id BIGINT NOT NULL DEFAULT 0,
    -- Failure reason for status='failed' (never raw upstream payloads).
    error TEXT NOT NULL DEFAULT '',
    -- Model output kept for admin debugging, truncated by the writer.
    raw_output TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_support_ticket_ai_reviews_urgency
    ON support_ticket_ai_reviews (urgency_score DESC);
