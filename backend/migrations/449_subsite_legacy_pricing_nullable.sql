-- 分站重构（#1452）：进货/售价倍率改为沿用分组倍率＋加价推导，subsite_groups 的
-- legacy 定价列仅为兼容保留。新写入路径（M4 一键授权等）不再提供这两列的值，
-- 故放宽其 NOT NULL 约束；存量数据不受影响，旧代码显式写入时行为不变。
ALTER TABLE subsite_groups
    ALTER COLUMN purchase_multiplier DROP NOT NULL,
    ALTER COLUMN sell_multiplier DROP NOT NULL;

COMMENT ON COLUMN subsite_groups.purchase_multiplier IS 'Deprecated: 仅为兼容保留，进货下限由 groups 决定';
COMMENT ON COLUMN subsite_groups.sell_multiplier IS 'Deprecated: 仅为兼容保留，售价由加价推导决定';
