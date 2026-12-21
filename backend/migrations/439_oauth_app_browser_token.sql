-- A browser grant rotates and expires with the parent access token.
ALTER TABLE oauth_app_sessions ADD COLUMN IF NOT EXISTS browser_hash text;
CREATE UNIQUE INDEX IF NOT EXISTS oauth_app_browser_hash_idx ON oauth_app_sessions(browser_hash) WHERE browser_hash IS NOT NULL;
