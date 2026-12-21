CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_redeem_positive_receipts
    ON redeem_codes (used_at DESC,id DESC)
    WHERE status='used' AND (type IN ('balance','admin_balance') AND value>0 OR type='subscription');
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_payment_receipt_code
    ON payment_orders (recharge_code,user_id) WHERE paid_at IS NOT NULL AND recharge_code<>'';
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_catfk_receipt_ids
    ON catfk_orders USING GIN (receipt_redeem_ids);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_catfk_receipt_time
    ON catfk_orders (redeemed_at DESC) WHERE status='redeemed';
