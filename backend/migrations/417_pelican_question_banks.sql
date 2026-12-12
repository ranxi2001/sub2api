-- One row per administrator edit, never per sample. A delayed scheduled test
-- uses the bank published at its original due time, even across server replicas.
CREATE TABLE IF NOT EXISTS pelican_question_banks (
    revision BIGINT PRIMARY KEY CHECK (revision > 0),
    published_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    questions JSONB NOT NULL CHECK (jsonb_typeof(questions) = 'array' AND jsonb_array_length(questions) BETWEEN 1 AND 100)
);
