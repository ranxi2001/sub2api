-- One provider record is one upstream login. NULL keeps today's behavior: the
-- accounts under it are limited only by their own concurrency.
ALTER TABLE mature_providers ADD COLUMN IF NOT EXISTS max_concurrency INTEGER
    CHECK (max_concurrency BETWEEN 1 AND 1000000);
