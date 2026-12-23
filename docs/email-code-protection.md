# 邮件验证码滥用防护

在 **系统设置 → 安全与认证 → 邮件验证码滥用防护** 打开开关并保存。新安装和升级默认关闭。设置只对管理员可见，保存后的下一次发码读取新配置。站点已有的 Turnstile 等人机验证、注册策略、认证路由限流、登录失败防护和验证码校验仍然生效。

## 上线前检查

1. 确认所有实例使用同一数据库和 Redis 逻辑库。先升级全部实例，再打开开关。旧实例无法参与统一计数。
2. 检查 `server.trusted_proxies`，只列实际受信的反向代理，并让边缘代理正确处理客户端传入的转发头。防护使用 Gin 的可信代理链和项目的 `GetTrustedClientIP`。直接连接者无法用自报的转发头切换身份。该判断独立于 API Key ACL 的旧版转发头信任选项。
3. 参考日常高峰的每分钟发信量、共享出口规模以及不同用途的占比设置额度。学校、公司或运营商 NAT 的大量用户可能共用一个 IP。先看审计中的原因，再调整对应项。

## 哪些请求共用额度

路径相对 `/api/v1`。只有业务校验通过、确实要发信的请求才会申请额度。未通过人机验证、格式校验、无效的 OAuth 待注册会话和不存在的找回密码目标不会扣本层额度。

| 入口 | 审计中的用途 | 执行位置 | 预留池 |
| --- | --- | --- | --- |
| `POST /auth/send-verify-code` | `registration` | 入队前 | 注册 |
| `POST /auth/oauth/pending/send-verify-code` | `oauth` | 直发前 | 注册 |
| `POST /auth/forgot-password` | `recovery` | 重置链接入队前 | 找回密码 |
| `POST /user/account-bindings/email/send-code` | `binding` | 直发前 | 绑定邮箱 |
| `POST /user/notify-email/send-code` | `notification` | 直发前 | 通知邮箱 |
| `POST /user/totp/send-code` | `totp` | 取到账号邮箱后、入队前 | TOTP |

注册和密码找回的内部同步入口同样检查。队列工作线程只执行已获准的任务。模板回退到传统邮件时也不重复扣量。账单通知、运维告警、团队邀请、后台测试邮件等不走此检查。

公开发码入口仍保留原先每 IP、每路由每分钟 5 次的限制。通知邮箱还保留每账号 10 分钟 5 次的限制。原有验证码冷却 60 秒和密码重置队列冷却 30 秒独立生效。新限制拒绝时通常返回 HTTP 429 和 `VERIFY_CODE_TOO_FREQUENT`。密码找回仍返回相同的成功提示，避免通过响应判断账号状态。注册与 OAuth 发码成功时的 `countdown` 反映配置的冷却秒数。

## 参数与默认值

管理员可在 `GET /api/v1/admin/settings` 读取 `email_code_protection`。通过同一路径的 PUT 修改时，可只提交对象中需要修改的字段。省略整个对象保留旧值。下例只打开防护并调整每 IP 的次数。

```json
{
  "email_code_protection": {
    "enabled": true,
    "ip_max": 25
  }
}
```

| 字段 | 默认 | 范围 | 含义 |
| --- | ---: | --- | --- |
| `enabled` | false | 布尔 | 独立开关 |
| `window_minutes` | 10 | 1–60 | 来源、账号和邮箱使用的滚动窗口，单位为分钟 |
| `ip_max` | 20 | 1–10000 | 同一来源合计获准的次数 |
| `ip_distinct_max` | 8 | 1–10000 | 同一来源可以触达的不同邮箱数 |
| `user_max` | 8 | 1–1000 | 同一已登录账号合计获准的次数 |
| `user_distinct_max` | 4 | 2–1000 | 同一账号触达新邮箱的上限，超过时触发临时限制 |
| `email_max` | 4 | 1–1000 | 同一收件邮箱合计获准的次数 |
| `cooldown_seconds` | 60 | 60–3600 | 同一收件邮箱两次获准之间的最短秒数 |
| `user_block_minutes` | 15 | 1–1440 | 暂停该账号发码的分钟数 |
| `shared_per_minute` | 60 | 1–10000 | 全站所有用途共用的滚动 60 秒额度 |
| `reserve_per_minute` | 5 | 1–1000 | 五个用途池各自保留的滚动 60 秒额度 |

先消耗共享额度，耗尽后只能使用本用途预留，默认每 60 秒全站最多 85 次。注册与 OAuth 合计最多占用 65 次，其余四个池各保留 5 次。共享额度耗尽且本池已满时，即使来源、账号和邮箱同时更换也会拦截。同一用途内的合法请求仍可能受突发影响，预留不豁免 IP、邮箱或账号限制。

IP 身份复用 `authguard.IPKey`，IPv4 映射地址合并，原生 IPv6 按 /64 聚合。目标邮箱复用注册别名归一化，再做 SHA-256 摘要。大小写、首尾空白、域名尾点、加号后缀及 Gmail 的别名变体可能共用额度。对确实区分加号后缀的邮箱服务，这可能造成误伤。实际投递地址和验证码存储格式保持原样。

登录后的三个入口取认证上下文中的用户 ID，不信任请求体提供的账号。只有在窗口内已经获准触达多个不同邮箱，继续请求新的目标时才触发账号临时限制。重复点击、输错验证码、单个邮箱的冷却或全站突发不会单独触发账号限制。限制只影响发码，既有验证码仍可验证，用户可以登录。期间重试不续期，到期后仍需满足当前滚动窗口，账号状态不会被永久修改。

## 运行、审计与回滚

- 开启后，每次候选发信读取一项数据库设置，Redis Lua 使用服务端时间原子检查、占位和设置 TTL。滚动次数与不同邮箱用有序集合记录，拒绝不消耗容量。每笔申请使用服务端生成的唯一标识，脚本重试不会重复占位。已有窗口和限制随 TTL 失效，更改配置不会补算已过期的历史。
- 指标统计获准尝试。队列满、存储失败、原有冷却或投递失败都可能使实际发信更少。失败后不退还额度，以免并发重复投递。普通通知无需预留额度。
- 审计沿用原路由与操作者 ID，附带 `source`、`result`、`reason_code`、`degraded`。六个发码路由省略请求体、查询参数、操作者邮箱和凭据。安全日志事件名为 `email_code_protection`，只输出用途、结果、原因与降级标记。新限流键和汇总指标不含明文邮箱、验证码、邮件正文或密钥。
- 共享 Redis 的 `email_code:{protection}:stats:YYYYMMDD` 按 UTC 日期聚合，字段为 `用途:原因`，保留约 48 小时。比如 `registration:allowed` 是注册从共享额度获准的次数。每个用途将 `allowed` 与 `reserved` 相加得到总获准数。其余原因包括 `cooldown`、`email_rate`、`ip_rate`、`ip_distinct`、`user_rate`、`user_distinct`、`user_block` 和 `site_burst`。无可信来源时拒绝。未到达本层的请求不计入指标。
- Redis 脚本异常时，每个实例使用加锁的本地应急额度。相同 IP、账号或邮箱在窗口与冷却两者中较长的时间内最多获准一次。每分钟共享最多 5 次且不超过配置，每种用途另留 1 次。降级时通过审计和日志观察 `degraded=true`，本地限额拒绝记为 `local_rate`。不同实例和正常 Redis 之间不共享应急历史，重启后重置，故障期间总上限会随实例数增长。原有限流中间件和验证码存储仍依赖 Redis，完全断开时部分入口会先拒绝请求或无法保存验证码。故障时不会绕过这些原有校验。
- 使用现有设置表的一项 JSON 值，无新表、列、迁移版本、外部验证服务或驻留任务。缺少设置时保持关闭。无法读取配置时返回服务不可用，已存配置损坏时使用开启状态的保守默认值。可先关闭开关再回滚二进制。关闭后停止新计数，已入队任务继续执行，未到期限制在重新启用时仍有效。旧版本忽略新键。

## 隔离验证

使用仓库测试环境，在 `backend` 中执行。单元测试用模拟 SMTP、HTTP 传输和 miniredis，集成测试通过仓库的 PostgreSQL、Redis 测试容器运行，写码探针在调用邮件服务前结束流程。无需配置任何真实邮件服务。

```sh
go test -tags=unit ./internal/service ./internal/handler ./internal/handler/admin ./internal/server/middleware ./internal/server -run 'Test(EmailCode|SettingsEmailCode|APIContracts)'
go test -race -tags=unit ./internal/service -run '^TestEmailCodeProtection'
go test -tags=integration ./internal/repository -run '^TestEmailCodeProtectionRedis$'
```

在 `frontend` 中执行设置页、搜索定位和新功能提示回归。

```sh
pnpm exec vitest run src/views/admin/__tests__/SettingsView.spec.ts src/utils/__tests__/settingsSearch.spec.ts src/components/common/__tests__/NewFeatureBadge.spec.ts
```
