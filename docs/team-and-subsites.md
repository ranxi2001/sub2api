# 公司团队与白标分站（#1177）

production 基线：`1c176b7f31084b7cc60eeeda107cad2406f78d95`。
参考：kiss-kedaya/sub2api `3b35a621501e298260c299e50177b7e1517edc9b`。
团队模型/角色/邀请实现适配其团队模块与后续权限修复。两仓库独立演进，未整包合并。

## 已确认范围

- 公司团队：owner/admin/member、邀请与移除、团队独立钱包、成员和团队预算、团队 Key、用量归属。
- 白标分站：独立域名与品牌、本站客户、渠道展示与售价、收益明细及结算。
- 主站统一收款；分站按售价赚差价。复用现有支付与代理商结算，不接入分站独立支付或托管私钥。
- 团队绑定所属站点；成员、邀请、Key 与账本不能跨站操作。
- 沿用当前同步扣费与 quote/dedup 回执，保留故障恢复、DeepSeek SSE 和现有协议兼容。

## 开发状态

开发中；尚未提交 PR、验证、合并、发布或部署。迁移和调用链须一起验收。

## 代码来源与适配

以下实现来自 kiss-kedaya/sub2api `3b35a621501e298260c299e50177b7e1517edc9b`：
团队模型/服务/事务仓储、团队 CRUD/邀请/钱包 HTTP 处理、团队路由、前端团队列表/工作区/邀请页、API/类型/状态/文案/格式化、域名/品牌校验、DNS 所有权验证与差价计算。相关团队来源提交为 `b10b2721f6544096583f1e065a7291d9182cc411`、`680bfa0a29d93f90ffa96996bddea61f982501aa`、`4b024179e98bd73879102b41649a17032210c063`。继续遵循仓库 LGPL-3.0 许可。

适配边界：付款继续由主站现有支付模块处理；对方异步结算/outbox 使用本 fork 的同步 dedup/quote 与恢复事务替代；Nuxt UI 组件通过本地 Vue/Tailwind 组件适配，不迁移整个页面运行框架。DNS TXT 前缀改为 `_sub2api-verification.`。

## 个人余额转入团队钱包

### 用户如何操作

在团队工作台打开「钱包与账单」，选择「从个人余额转入」。只有有效的拥有者和管理员可以转入，面板只展示操作者本人的资金。管理员出资规则、二次验证和拥有者转出上限保持原样。

- **本次可转入有数值**时，可以直接填写金额或选择「全部」。预付视频等有确定费用的请求仍可继续。已由批次账本核对的个人冻结款已从个人余额扣除，不再重复扣减。
- **仍有个人请求未定价**时，弹窗每 3 秒重新查询。用户可勾选「等当前请求结算后按填写金额转入」，输入金额并完成验证。确认后，正在运行的请求继续执行。新进入的个人计费请求最多排队 5 秒，给当前请求留出结算时间。超时、待核对或可转额度下降到填写金额以下时，本次转入失败，系统不会改小金额或留到后台执行。长时间运行的请求可能需要等其完成再试。
- **需要核对**时，请向管理员提供账号、团队和大致发生时间。不要提供密码、验证码、API Key 或请求内容。存在长期占用时，重复提交转入没有帮助。
- 网络中断可能发生在事务提交之后。遇到未知结果先查团队流水。程序重试时使用原 `ref_id`、原金额和原团队。

### 接口与资金计算

交互式用户通过 `GET /api/v1/teams/:id/wallet/deposit/preview` 查看本人的转入预览。接口禁止缓存。原有拥有者专用的 `wallet/preview` 权限不变。停用且欠款的团队仅允许拥有者偿还欠款，上限为欠款绝对值。

| 字段 | 含义 |
| --- | --- |
| `balance`、`frozen_balance` | 当前个人账面余额、已单独冻结的金额 |
| `pending_debits` | 待扣的个人计费事件、合并结算待扣款及待偿自动授信 |
| `reserved_amount` | 同一占用按预留和待扣的较大者计算，此处仅包括尚未被待扣覆盖的部分 |
| `active_requests`、`waiting_requests`、`review_requests` | 个人占用总数、等待定价数和需要核对的记录数 |
| `frozen_mismatch` | 个人冻结额与该用户所有个人批量图片、预付视频的在冻结账本金额不相等 |
| `available` | 本次可转入的上限。金额无法确定时为 0，界面显示为待确认 |
| `waiting_limit` | 等待期间可填写的上限。未确定的费用尚未扣减，最终仍要复核 |

可转入额度由个人余额减去待扣款和未覆盖的请求预留，再应用单笔上限和偿债上限，最低为零。数据库使用精确金额，沿用 8 位小数。用户行锁串行化请求登记、已知预留、冻结和转入。提交从数据库重新核算，即使预览时可转，也不能越过已变化的额度。

`POST /api/v1/teams/:id/wallet/deposit` 继续沿用原有校验和幂等处理。可选字段 `wait_for_settlement` 默认关闭。开启后也要先尝试原子转入，只有遇到可等待的个人请求时才会建立该用户的短期排队窗口。窗口只存用户 ID、随机标识和过期时间。等待时释放数据库连接和事务。到期只结束排队优先权，绝不解除任何账务占用。旧客户端仍能使用原接口，错误码 `TEAM_UNSETTLED_PERSONAL_BILLING` 和 `USER_INSUFFICIENT_BALANCE` 保持不变。

### 异常与排查

`personal_transfer_leases` 中，`active` 表示费用待确认，超过 15 分钟仅将界面提示改为需要核对。`bounded` 保存可证明的上限，包括确定不扣个人余额的固定单组订阅文本请求和不可变的视频预扣命令。`legacy` 是旧记录或旧实例写入的记录，`review` 表示结算结果不确定。没有上限时保留限制，不以 Redis 估价或记录年龄放行。

带个人占用的用量任务在队列溢出时走同步兜底。Responses WebSocket 每轮单独登记，回调与下一轮交叠时各自结算。直接计费失败时，系统尝试按原始请求、用户、个人 Key 和占用标识写入持久化事件。恢复任务只重放原计费指令。单笔和批量扣费都在同一事务内释放对应占用。已提交但响应丢失时，已删除的占用不会再创建新的待扣事件。清理发生临时错误时会重试。数据库持续不可用、进程在保存凭据前中断等情况仍需人工核对。

旧批量结算可能留下已扣款的占用。对于 `legacy` 记录，系统要求唯一一条已成功扣款的持久化事件、本人个人 Key、正式用量记录和在线或归档去重指纹全部匹配。预览时排除已证实的占用，首次成功转入时在同一事务内清理。预览、转入失败和幂等重放均不会写入清理结果。无凭据、多个不同事件共用同一占用或存在待扣余额的记录不会按此规则解除。

有查账权限的管理员可以在只读连接中执行以下查询。将 `NULL::bigint` 改为发起转入的个人用户数字 ID，按需设置查询超时。查询仅关联待处理和待完成缓存同步的事件，输出不含请求正文和密钥。

```sql
WITH target AS (SELECT NULL::bigint AS user_id),
holds AS (
    SELECT coalesce(sum(hold_amount), 0) AS held
    FROM batch_image_money_holds h JOIN target t USING (user_id)
    WHERE h.team_id IS NULL AND h.state = 'held'
),
events AS (
    SELECT e.payload->'command'->>'funding_lease_id' AS lease_id,
           e.state, e.attempts, e.next_attempt_at, e.failure_code
    FROM usage_billing_events e JOIN target t
      ON (e.payload->'command'->>'UserID')::bigint = t.user_id
    WHERE e.state IN ('pending','applied')
      AND e.payload->'command'->>'team_id' IS NULL
)
SELECT u.frozen_balance, h.held, l.created_at, left(md5(l.id), 12) AS lease_tag,
       l.funding_state, l.reserved_amount, e.state, e.attempts,
       e.next_attempt_at, e.failure_code
FROM target t JOIN users u ON u.id = t.user_id CROSS JOIN holds h
LEFT JOIN personal_transfer_leases l ON l.user_id = t.user_id
LEFT JOIN events e ON e.lease_id = l.id
WHERE u.deleted_at IS NULL
ORDER BY l.created_at;
```

1. 冻结额不一致时，核对个人批次账本、视频预扣和任务回执。通过对应任务的结算或退款流程修复。
2. 有 `pending` 时检查恢复任务和失败原因。已有 `applied` 时核对去重记录、用量和缓存同步，避免二次扣款。
3. 未匹配事件时，继续核对是否仍在执行、异步媒体回执、旧实例及 `blocked`、`legacy`、`complete` 状态。只在确认已经结算、明确无费用或完成授权核销后，按完整占用 ID 单笔对账并保留审计。查询中的短标识只供比对。不要按时间批量删除记录，也不要清零冻结金额。

### 发布与回退

先执行迁移 429 和 430，再升级网关、恢复任务及面板。430 使用并发索引，按仓库的非事务迁移规则执行。混合版本期间旧节点仍可能阻止转入，也可能不参与短期排队，最终额度仍由转入事务复核。回退时保留新增表、列和待处理计费事件，旧版会继续使用原来的保守限制。
