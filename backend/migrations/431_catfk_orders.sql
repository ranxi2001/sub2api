CREATE TABLE IF NOT EXISTS catfk_orders (
    trade_no VARCHAR(128) PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id),
    shop_url TEXT NOT NULL,
    goods_key VARCHAR(128) NOT NULL,
    quantity INTEGER NOT NULL CHECK (quantity > 0),
    visitor_id VARCHAR(64) NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'paid', 'redeemed')),
    amount NUMERIC(24, 8) NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_checked_at TIMESTAMPTZ,
    redeemed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS catfk_orders_reconcile_idx ON catfk_orders (shop_url, created_at)
    WHERE status IN ('pending', 'paid');
