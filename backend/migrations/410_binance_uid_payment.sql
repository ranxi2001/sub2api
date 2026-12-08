-- Personal Binance Pay uses an order reference and permanent receipt replay guards.

-- Deliberately no cascading FK: deleting an order must never make its payment
-- reference or receipt available for a new order, including late transfers.
CREATE TABLE IF NOT EXISTS binance_payment_allocations (
    receiver_id TEXT NOT NULL,
    reference TEXT NOT NULL,
    order_id BIGINT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_checked_at TIMESTAMPTZ,
    PRIMARY KEY (receiver_id, reference)
);
CREATE TABLE IF NOT EXISTS binance_payment_receipts (
    receiver_id TEXT NOT NULL,
    transaction_id TEXT NOT NULL,
    order_id BIGINT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (receiver_id, transaction_id)
);
