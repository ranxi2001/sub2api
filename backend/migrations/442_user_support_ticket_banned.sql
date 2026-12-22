-- Add the per-user support ticket ban flag: banned users cannot create
-- tickets, post new ticket messages, or reopen their tickets (read access
-- to their own tickets is unchanged).
-- Rollback: ALTER TABLE users DROP COLUMN IF EXISTS support_ticket_banned;
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS support_ticket_banned BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN users.support_ticket_banned IS 'Whether this user is banned from submitting support tickets (create / reply / reopen).';
