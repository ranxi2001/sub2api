ALTER TABLE pelican_self_tests ADD COLUMN IF NOT EXISTS personal BOOLEAN NOT NULL DEFAULT FALSE;

-- Saved personal prompts are independent of work retention and site bank revisions.
CREATE TABLE IF NOT EXISTS pelican_personal_banks (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    revision BIGINT NOT NULL,
    questions TEXT[] NOT NULL
);
