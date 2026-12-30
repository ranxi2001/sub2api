CREATE TABLE IF NOT EXISTS custom_api_task_holds (
    id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    api_key_id BIGINT NOT NULL,
    group_id BIGINT,
    team_id BIGINT,
    subscription_id BIGINT,
    amount NUMERIC(20,8) NOT NULL CHECK (amount >= 0 AND amount <> 'NaN'::numeric),
    task_id BIGINT UNIQUE REFERENCES custom_api_tasks(id),
    state TEXT NOT NULL DEFAULT 'held' CHECK (state IN ('held', 'released', 'captured')),
    daily_window_start TIMESTAMPTZ,
    weekly_window_start TIMESTAMPTZ,
    monthly_window_start TIMESTAMPTZ,
    expires_at TIMESTAMPTZ NOT NULL DEFAULT (clock_timestamp() + interval '5 minutes'),
    cache_updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    cache_version BIGINT NOT NULL DEFAULT 1,
    cache_dirty BOOLEAN NOT NULL DEFAULT TRUE,
    CHECK (subscription_id IS NULL OR (team_id IS NULL AND group_id IS NOT NULL)),
    CHECK (state <> 'captured' OR task_id IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS custom_api_task_holds_expiry ON custom_api_task_holds (expires_at, id)
    WHERE state = 'held' AND task_id IS NULL;
CREATE INDEX IF NOT EXISTS custom_api_task_holds_cache ON custom_api_task_holds (cache_updated_at, id)
    WHERE cache_dirty;
CREATE INDEX IF NOT EXISTS custom_api_task_holds_key ON custom_api_task_holds (api_key_id)
    WHERE state = 'held';
CREATE INDEX IF NOT EXISTS custom_api_task_holds_personal ON custom_api_task_holds (user_id)
    WHERE state = 'held' AND team_id IS NULL AND subscription_id IS NULL;
CREATE INDEX IF NOT EXISTS custom_api_task_holds_team ON custom_api_task_holds (team_id, user_id)
    WHERE state = 'held' AND team_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS custom_api_tasks_held_due ON custom_api_tasks (check_at)
    WHERE state IN ('held_running', 'held_succeeded');
