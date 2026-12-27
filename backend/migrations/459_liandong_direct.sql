-- Server-direct Liandong WeChat recharge tasks (no local desktop assistant).
-- Never store card secrets or merchant credentials in this table.
CREATE TABLE IF NOT EXISTS liandong_tasks (
    id VARCHAR(32) PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id),
    shop_url TEXT NOT NULL,
    goods_key VARCHAR(128) NOT NULL,
    face INTEGER NOT NULL,
    channel VARCHAR(24) NOT NULL DEFAULT 'WeixinNative',
    trade_no VARCHAR(128) UNIQUE,
    native_qr VARCHAR(256),
    contact VARCHAR(32) NOT NULL UNIQUE,
    visitor_id VARCHAR(32) NOT NULL,
    coupon_code VARCHAR(64) NOT NULL DEFAULT '',
    phase TEXT NOT NULL CHECK (phase IN ('creating', 'pending', 'paid', 'redeemed', 'closed')),
    cancel_req BOOLEAN NOT NULL DEFAULT FALSE,
    orig_fen INTEGER NOT NULL DEFAULT 0,
    discount_fen INTEGER NOT NULL DEFAULT 0,
    pay_fen INTEGER NOT NULL DEFAULT 0,
    credited_cents INTEGER NOT NULL DEFAULT 0,
    bonus_cents INTEGER NOT NULL DEFAULT 0,
    coupon_id BIGINT NOT NULL DEFAULT 0,
    payment_order_id BIGINT NOT NULL DEFAULT 0,
    created_sec BIGINT NOT NULL,
    due_sec BIGINT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS liandong_active_user ON liandong_tasks(user_id)
    WHERE phase NOT IN ('redeemed', 'closed');

CREATE INDEX IF NOT EXISTS liandong_due ON liandong_tasks(due_sec, created_sec)
    WHERE phase NOT IN ('redeemed', 'closed');

CREATE INDEX IF NOT EXISTS liandong_payment_order ON liandong_tasks(payment_order_id)
    WHERE payment_order_id > 0;
