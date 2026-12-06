ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS force_openai_ultrafast_oauth_only BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN groups.force_openai_ultrafast_oauth_only IS
    'Limit force_openai_ultrafast to OpenAI accounts with type=oauth; false preserves the existing all-account scope';

ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS force_openai_fast_oauth_only BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN groups.force_openai_fast_oauth_only IS
    'Limit force_openai_fast to OpenAI accounts with type=oauth; false preserves the existing all-account scope';
