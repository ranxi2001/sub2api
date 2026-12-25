-- 退款扣回邀请返利：
--   action 新增 reverse（amount 为负数，累计返利 = accrue + reverse 之和）。
--   base_amount：accrue 记录产生该笔返利的充值金额，reverse 记录本次扣回对应的退款金额；
--                历史流水无法可靠反推，保持 NULL，扣回时按邀请人当前返利比例估算。
--   source_ledger_id：reverse 指向被扣回的 accrue 流水，用于保证同一笔返利不会扣回超过其入账金额。
ALTER TABLE user_affiliate_ledger
    ADD COLUMN IF NOT EXISTS base_amount DECIMAL(20,8) NULL;

ALTER TABLE user_affiliate_ledger
    ADD COLUMN IF NOT EXISTS source_ledger_id BIGINT NULL REFERENCES user_affiliate_ledger(id) ON DELETE SET NULL;

COMMENT ON COLUMN user_affiliate_ledger.action IS 'accrue|reverse|transfer|withdraw';
COMMENT ON COLUMN user_affiliate_ledger.base_amount IS 'accrue：产生返利的充值金额；reverse：本次扣回对应的退款金额；其他或历史流水为 NULL';
COMMENT ON COLUMN user_affiliate_ledger.source_ledger_id IS 'reverse 流水对应的 accrue 流水 ID；其他流水为 NULL';

CREATE INDEX IF NOT EXISTS idx_user_affiliate_ledger_source_ledger_id
    ON user_affiliate_ledger (source_ledger_id)
    WHERE source_ledger_id IS NOT NULL;
