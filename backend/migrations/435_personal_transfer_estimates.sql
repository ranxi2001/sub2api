-- Estimated exposure only affects deposits. It never proves settlement or
-- changes the lease state. NULL covers old writers and unpriced requests.
ALTER TABLE personal_transfer_leases
    ADD COLUMN IF NOT EXISTS estimated_amount NUMERIC(20,8)
        CHECK (estimated_amount > 0 AND estimated_amount < 'Infinity'::numeric);
