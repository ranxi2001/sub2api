-- Tasks of custom upstream interfaces. A task is charged when it succeeds,
-- also if the customer never asks for the result. No prompt or key in here.
CREATE TABLE IF NOT EXISTS custom_api_tasks (
    id BIGSERIAL PRIMARY KEY,
    api VARCHAR(40) NOT NULL,
    task_id VARCHAR(256) NOT NULL,
    user_id BIGINT NOT NULL,
    api_key_id BIGINT NOT NULL,
    group_id BIGINT,
    account_id BIGINT NOT NULL,
    model TEXT NOT NULL,
    upstream_model TEXT NOT NULL DEFAULT '',
    state VARCHAR(20) NOT NULL DEFAULT 'running',
    error TEXT NOT NULL DEFAULT '',
    checks INTEGER NOT NULL DEFAULT 0,
    data JSONB NOT NULL DEFAULT '{}'::jsonb,
    check_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS custom_api_tasks_upstream ON custom_api_tasks (api, account_id, task_id);
CREATE INDEX IF NOT EXISTS custom_api_tasks_owner ON custom_api_tasks (api, task_id, api_key_id);
CREATE INDEX IF NOT EXISTS custom_api_tasks_due ON custom_api_tasks (check_at) WHERE state IN ('running', 'succeeded');
CREATE INDEX IF NOT EXISTS custom_api_tasks_recent ON custom_api_tasks (created_at DESC);
