-- 分组对客户开放的接口格式。空数组表示不限制，升级后行为不变。
ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS api_formats JSONB NOT NULL DEFAULT '[]'::jsonb;

COMMENT ON COLUMN groups.api_formats IS '对客户开放的接口：chat_completions、responses、anthropic、gemini、openai_images；空数组表示不限制';
