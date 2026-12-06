# 上游声明倍率保护

账号编辑中“上游声明倍率保护”单独保存。默认关闭；管理员设置上游接口声明的有效倍率上限、报价最长有效时间（60–3600 秒）和恢复滞回（大于 0、最大 50%）。上限超过时持有本策略的暂停；自动恢复开启且倍率降至 `上限 × (1 - 滞回百分比)` 时，只解除本策略。关闭策略立即解除其暂停记录，不改人工调度开关。

这是 **Sub2API 接口声明倍率阈值**，不是采购单价或毛利比较。不能用上游倍率直接比较本站分组售价倍率。当前账单探测无完整模型、协议、币种、计费单位、输入/输出/缓存、服务档单价口径，售价比较暂不提供。

只接受同一账号经新 parser 完整验证单组身份、写有内部 `cost_guard_scope_verified` 标记的已持久化 Sub2API `sub2api.key_billing` schema v1、`token` scope、成功且新鲜的快照；按报价的 resolved rate 和峰谷时段重算当前 effective rate。账号身份编辑由既有探测持久化路径清除旧报价，写入保护结果仍用 `updated_at` CAS。旧版本清洗的 v1 快照也视为归属未知，等既有周期刷新，不主动新增探测。没有账号统计倍率/默认 1.0 兜底。零价、失败、缺失或过期报价、未知 provider、无法归属的 multi-group 均记为无法判定：不新停、不自动恢复已有保护。过期不等于安全。

复用现有每分钟 probe runner，只做本地判断，不发额外上游或模型请求。每轮最多 100 个账号、有 10 秒截止，游标跨轮推进并回绕；总延迟随已启用账号数增加，稳定 leader 下约 `ceil(账号数/100)+1` 分钟（包括回绕空批）；进程重启或换 leader 的游标变化可能进一步延长。多节点沿用探测 leader/cadence 锁收口，本地扫描失败仅记录日志，不阻断原有报价/余额探测；重启从首批开始。探测总开关关闭不停止对已有保护的状态核对。禁用本策略走单独 API 立即处理，无需等待下一轮。

持有状态写在 `extra.upstream_cost_guard_state`，独立于 `schedulable`、欠费、鉴权、质量和熔断状态。保存配置/应用结果与 scheduler outbox 在同一 SQL 语句内提交，复用现有跨节点快照刷新；scheduler projection 保留独立 hold，准入通过 `Account.IsSchedulable` 检查。普通编辑、批量 extra 和复制账号不能注入或复活保护配置/状态。配置与旧 worker 使用账号更新时间拒绝过期写入。

管理员 API（现有 admin middleware）：`GET/PUT /api/v1/admin/accounts/:id/cost-guard`。PUT 仅接受 `{revision, config}`，config 只允许 `enabled, auto_resume, max_rate_multiplier, max_age_seconds, hysteresis_percent`，不接受观察值或暂停状态。冲突返回 409，重新读取后再保存。UI 区分当前计算结果与已应用保护记录；账号列表显示持有状态。新功能提示 ID：`upstream-declared-rate-guard-20261206`，编辑卡和账号列表共用，关闭行为沿用管理员浏览器 localStorage。

新增仅索引迁移 `409_upstream_cost_guard_scan.sql`，使默认关闭时扫描仅访问空的候选索引；无数据回填。回滚到不支持该独立 hold 的二进制会忽略其调度保护；回滚前应由管理员处理仍处于保护暂停的账号，不能宣称旧二进制仍执行本策略。

来源：定向适配 kiss-kedaya/sub2api@0a0fd0568d1d0f0f17deba3e605ea1e015b3b257 的 custom 策略、freshness、独立所有权、CAS/outbox/keyset 思路。舍弃其卖价倍率比较、账户倍率 fallback、直接改 schedulable 及非本 fork 所有权表；model auto-sync 由另一项处理。
