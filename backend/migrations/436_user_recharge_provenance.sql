-- Preserve exact linkage for newly fulfilled native card-shop orders.
-- Legacy rows deliberately stay unlinked: timestamps/amounts are not identity.
ALTER TABLE catfk_orders
    ADD COLUMN receipt_redeem_ids BIGINT[] NOT NULL DEFAULT '{}',
    ADD COLUMN receipt_paid_amount NUMERIC(24,8)
        CHECK (receipt_paid_amount >= 0 AND receipt_paid_amount < 'Infinity'::numeric);
