-- Personal Binance Pay needs exact token amounts and permanent replay guards.
ALTER TABLE payment_orders ALTER COLUMN pay_amount TYPE NUMERIC(20,8);

-- Deliberately no cascading FK: deleting an order must never make its payment
-- amount or receipt available for a new order, including late transfers.
CREATE TABLE IF NOT EXISTS binance_payment_allocations (
    receiver_id TEXT NOT NULL,
    amount_units BIGINT NOT NULL CHECK (amount_units > 0),
    order_id BIGINT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_checked_at TIMESTAMPTZ,
    PRIMARY KEY (receiver_id, amount_units)
);
CREATE TABLE IF NOT EXISTS binance_payment_receipts (
    receiver_id TEXT NOT NULL,
    transaction_id TEXT NOT NULL,
    order_id BIGINT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (receiver_id, transaction_id)
);
