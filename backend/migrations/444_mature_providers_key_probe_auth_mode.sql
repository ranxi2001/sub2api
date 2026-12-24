-- key_probe providers (Sub2API upstreams) store no console credential: their
-- wallet balance is derived from member accounts' billing-probe snapshots.
-- Widen the auth_mode check constraint created by 346 to admit the new mode.
ALTER TABLE mature_providers
    DROP CONSTRAINT IF EXISTS mature_providers_auth_mode_check;

ALTER TABLE mature_providers
    ADD CONSTRAINT mature_providers_auth_mode_check
    CHECK (auth_mode IN ('token', 'password', 'key_probe'));
