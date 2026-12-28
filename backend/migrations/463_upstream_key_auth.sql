ALTER TABLE mature_providers
    DROP CONSTRAINT IF EXISTS mature_providers_auth_mode_check,
    DROP CONSTRAINT IF EXISTS mature_providers_site_type_check;

ALTER TABLE mature_providers
    ADD CONSTRAINT mature_providers_auth_mode_check
        CHECK (auth_mode IN ('token', 'password', 'key_probe', 'key')),
    ADD CONSTRAINT mature_providers_site_type_check
        CHECK (site_type IN ('sub2api', 'newapi', 'other')),
    ADD COLUMN hold JSONB;

ALTER TABLE provider_accounts
    ADD COLUMN observation JSONB,
    ADD COLUMN chosen_group TEXT NOT NULL DEFAULT '',
    ADD COLUMN chosen_rate NUMERIC(20,8),
    ADD COLUMN chosen_key_digest TEXT NOT NULL DEFAULT '';
