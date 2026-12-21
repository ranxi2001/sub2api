-- Freeze the exact question independently of scheduled history cleanup.
ALTER TABLE pelican_showcase_items
    ADD COLUMN IF NOT EXISTS question_config JSONB,
    ADD COLUMN IF NOT EXISTS max_tokens INTEGER;
UPDATE pelican_showcase_items i SET question_config = r.pelican_config,
    max_tokens = CASE WHEN a.platform = 'anthropic' THEN 32000 ELSE 0 END
FROM pelican_group_test_results r
JOIN pelican_group_test_plans p ON p.id = r.plan_id
JOIN accounts a ON a.id = r.account_id
WHERE i.source_result_id = r.id AND i.group_id = p.group_id AND i.question_config IS NULL;

-- Personal samples never occupy slots in the scheduled/public API gallery.
CREATE TABLE IF NOT EXISTS pelican_self_tests (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    api_key_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    model_id TEXT NOT NULL,
    batch_id UUID NOT NULL,
    sample INTEGER NOT NULL,
    request_id TEXT NOT NULL UNIQUE,
    source_kind TEXT NOT NULL DEFAULT '',
    source_id BIGINT NOT NULL DEFAULT 0,
    question_config JSONB NOT NULL,
    question_name TEXT NOT NULL,
    max_tokens INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('running','success','failed')),
    response_text TEXT NOT NULL DEFAULT '',
    error_code TEXT NOT NULL DEFAULT '',
    latency_ms BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ,
    removed_at TIMESTAMPTZ,
    UNIQUE (user_id, batch_id, sample)
);
CREATE INDEX IF NOT EXISTS idx_pelican_self_tests_user ON pelican_self_tests (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_pelican_self_tests_time ON pelican_self_tests (created_at DESC, id DESC);
