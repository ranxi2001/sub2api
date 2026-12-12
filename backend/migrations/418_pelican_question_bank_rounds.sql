-- One immutable assignment per original scheduled due time, shared by account
-- and group plans on every replica. NULL pins the built-in bank. Bank publication
-- timestamps alone cannot identify commit visibility: a publication can straddle
-- the due time. The first resolver's committed assignment is authoritative.
-- Do not prune these rows with result history: arbitrarily delayed plans and
-- retries must retain the same revision even after their old results expire.
CREATE TABLE IF NOT EXISTS pelican_question_bank_rounds (
    due_at TIMESTAMPTZ PRIMARY KEY,
    revision BIGINT REFERENCES pelican_question_banks(revision)
);
