-- Only an explicit pause made by an owner can be reversed from the team console.
-- Existing disabled teams retain their platform lock.
ALTER TABLE teams ADD COLUMN IF NOT EXISTS paused_by_owner boolean NOT NULL DEFAULT false;
