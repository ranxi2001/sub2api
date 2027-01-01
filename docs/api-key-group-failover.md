# API Key 跨分组故障转移（实验性，默认关闭）

管理员开关 `api_key_group_failover_enabled` 需同时开启 API Key 多分组。缺失、非法值及设置读取失败均按关闭处理；更新接口省略该字段保留原值。缓存最长约 5 秒。它独立于质量路由，不复用 `fallback_group_id`，不加入 public settings。

管理员新功能提示登记为 `NEW_FEATURE_NOTICES.groupFailover` / `api-key-group-failover-v1`，展示在设置页“功能开关”页签旁和跨分组故障转移设置标题。两处共用同一 ID，点击任一处即同步隐藏，按当前浏览器/管理员 localStorage 持久化，不影响其他功能提示。`SettingsView.spec.ts` 覆盖旧提示 A 已关闭、新提示 B 两入口同步关闭并重新挂载持久化，以及独立提示 C 仍可见；不承诺跨浏览器或服务端同步。

## 重要：可用性优先，不保证仅执行一次

此实现扩展了 #1445 最初的发送前范围：**除本地无可用账号外，也允许尚未向客户端输出的上游失败请求跨组重放。** 不应把启用此功能描述为“发送前安全重试”。

- **有可用备选时先跨组**：当前组无可用账号，或网关确认上游 HTTP 4xx/5xx、流内失败、连接错误、EOF、超时等可重试失败后，优先换组，不再先耗尽 handler 的同号重试和组内换号。最后一个可路由组保留原有组内兜底。服务层协议兼容处理仍可能先运行。
- 判断发生在网关处理失败时，不等日志入库。“使用记录 → 错误请求”可保留失败尝试，即使同一逻辑请求后来成功；历史错误不会重新执行。不能仅从最终 HTTP 状态或错误字符串推断上游失败。
- 上游收到 POST 后，即使断线、超时或报错，也可能已处理请求或产生费用。跨组重试可能重复执行并产生额外上游费用；本地无 usage 记录不证明供应商未收费。
- 现有已提交响应头超时的附加计费次数跨新鉴权尝试保留，不因切组清零。普通无用量错误不新增本地成功账单；有部分结果/用量时不跨组。
- **没有固定分组数上限**。只在请求开始时已绑定且当前仍获授权、支持该模型和请求的 OpenAI 分组中选择，不回访旧组，不并行发送。候选耗尽、客户端取消或可重放窗口结束即停止跨组。容量探测只是快照，下一轮可能因权限或容量变化而无法选组。
- 流式请求共享最多 30 秒的静默窗口，期间抑制网关心跳。有备选且剩余时间足够为当前组和下一组各保留至少 5 秒时，当前组用到剩余时间的一半仍无进展可提前切换。剩余时间不足时不再制造短超时；窗口内明确失败仍可换组。窗口到期恢复原有心跳和超时处理，不强制结束正在执行的请求。

## 请求边界

普通 HTTP POST：`/v1/responses`、`/responses`、`/backend-api/codex/responses`、`/v1/chat/completions`、`/chat/completions`，JSON 或 SSE。仅接受精确路径，无 query 或编码路径。请求必须能独立处理、为白名单内且无重复键的文本 JSON。允许明确的客户端会话标签、字符串 `prompt_cache_key` 和客户端 `function` 声明；标签只用于路由，不代表上游状态所有权。

重放上限为 **32 MiB（整个 JSON）**，仍受入口大小和请求体内存预算限制。初次校验为解码与副本临时申请最多 4 倍正文大小的额外预算，校验后跨尝试只保留一份原文。预算不足时不启用跨组。字节数与 Token 数不等价，不会扩大模型上下文上限。

不剥离、重建或猜测 `previous_response_id`、上游会话、托管工具、工具调用或结果、文件/媒体、opaque/owner-bound item 或 compact 历史来制造资格。不合格请求继续原流程，而非由此功能直接拒绝。

以下情况终止跨组：

- 客户端 Key/用户鉴权、权限、安全审核、策略、额度或本地 RPM 准入拒绝；严格 Codex ticket 响应校验拒绝、明确的请求参数错误和上游安全/会话策略拒绝。
- 用户取消、外层 deadline、槽位失租、panic 或 cleanup panic。
- 任意客户端输出：响应头、空 200、Flush、SSE 心跳/内容都算；writer 的 Unwrap/Hijack/Pusher 旁路同样关闭资格。
- Forward 返回非空结果（包括部分用量）、inflight 或 funding 标为不确定、自动补额恢复路径。
- 会话续接、WebSocket、Serverless、simple-mode 共享池、团队/组合组与会话约束等原限制。
- 上游失败重放限定已观察到原生 HTTP 传输结果的路径；Copilot SDK、不透明插件、区域计费等不得据此重放。没有原生传输证据的适配器错误保持原行为。

## 后续请求：成功组与账号粘性

- 对同样符合白名单的独立纯文本请求，支持客户端显式 `Session-Id` / `Session_id` / `X-Session-Id` / `X-Session_id` 或 `Conversation-Id` / `Conversation_id`。重复值、别名冲突、两类 ID 混用、控制字符及过长标识不加入跨组功能；不从 IP、提示词或 prompt-cache hint 猜会话。
- 绑定按用户、API Key ID、请求模型、接口/方法、服务档位、ID 类型和会话 ID 隔离；Redis key 使用散列，不保存明文 ID。JSON 与 SSE 共用同一逻辑会话。
- 首次或切组后的**完整成功响应**才原子记录“组＋账号”，成功续期 **1 小时**。失败、部分用量、`incomplete`、取消、租约丢失不更新或续期。选择账号/拿到槽位不等于成功；首次并发请求可能先各自选路；缓存内较新绑定尚未过期时，晚完成的旧请求不能覆盖它（比较包含版本号的完整值，防止 A→B→A 后旧请求覆盖）。
- 后续请求在重新鉴权和分组权限/订阅/模型检查后，优先成功组及成功账号；即使原组恢复、倍率变低或质量评分改变也不主动切回。仍复用原账号调度准入、限流、冷却与有界排队规则；本次可重试失败优先切组，新组完整成功后才更新绑定。
- 不依赖质量路由开关；关闭跨组开关后保留原有路由行为。绑定过期或 Redis 不可用时按现有规则重新选路；缓存故障时不依据未知状态覆盖旧绑定。
- 如果 Key 绑定了配置中的严格会话绑定组（`strict_session_affinity_group_ids`），整条请求保留原来的所有权/路由逻辑，不开启本功能；不以成功后可移动偏好替代原有发送前的严格账号声明。
- 这是**路由粘性**而不是模型缓存，也不会迁移或保证供应商缓存。`previous_response_id`、加密 owner item、托管工具/工具结果、媒体、WebSocket 等仍不跨组；无显式 ID 的请求仍按原有规则独立选组。

## 实现与计费

1. 外层 HTTP coordinator 保存受限原始 body，每组使用新的 HTTP request 与 Gin context。重试只在上一轮 `ServeHTTP` 全部 unwind 后发生，不在 handler 内修改 `apiKey.GroupID`。
2. 每次重试 uncached 读取 Key，重查开关、组授权、订阅/余额/平台配额、模型与路由政策；`BillingGroups` 快照不是准入凭据。Key 被撤销或身份变化立即拒绝。
3. Key/user 槽位先于 account。真实选号无可用账号时可切组；Responses 首次预选可早于资金预留，Chat 已建立的预留必须先释放。不依赖可能过时的容量 probe 作为准入凭据。
4. Forward 仅暂存有界终止错误（≤16 KiB）；判定本次传输失败、无输出与用量且账务状态明确后，才签发跨组凭据。成功流不缓存。每次新账号 Forward 及实际 egress 准入前清空传输观察，避免前一次网络错误为后一次本地拒绝提供资格。
5. 每个真正进入计费准入的目标组各检查并计入组 RPM；失败上游调用的账号 RPM 不回滚。逻辑请求的全局用户 RPM 仅递增一次，后续重新读取当前计数并检查新上限，不能跳过目标组策略。
6. 普通失败的 reservation/槽位按原生命周期释放后再换组；最终 usage、计费倍率、订阅与 `ConfirmGroupRouteServed` 属于实际成功组。资金不确定时不迁移请求。

## 回归命令

在 `backend/` 使用项目要求的 Go 版本：

```sh
go test -p=1 -tags=unit ./internal/service ./internal/repository ./internal/handler ./internal/handler/admin ./internal/server ./internal/server/middleware -run 'Test.*GroupFailover' -count=3 -timeout=120s
go test -p=1 -tags=unit ./internal/server ./internal/server/middleware ./internal/server/routes -timeout=120s
go test -p=1 -tags=unit ./internal/service -run 'TestBillingCacheService_CheckRPM' -timeout=90s
go build ./cmd/server
```

在 `frontend/`：

```sh
pnpm exec vitest run src/components/admin/GroupFailoverSettings.spec.ts src/views/admin/__tests__/SettingsView.spec.ts src/i18n/__tests__/localeKeyCompleteness.spec.ts
pnpm run typecheck
pnpm run build
```

## 本地真实 HTTP 验收与可操作体验台

`TestGroupFailoverLiveHTTPAcceptance` 使用真实 TCP 客户端、`ProvideHTTPServer`、鉴权/handler/scheduler、production HTTP transport 与本地受控上游；concurrency/RPM repository 经 go-redis 与 miniredis 执行协议和 Lua。所有槽位上限为 1，检查尝试间/完成后归零、SSE 片段先于上游完成到达客户端、最终组 usage/计费命令及无恢复 panic。包括开关、HTTP 错误、连接关闭、响应头超时、全组耗尽、托管工具/续接不合格、原文重放等场景。`TestChatGroupFailoverRealHandler` 在进程内使用替身上游覆盖 Chat 直连与 Responses 桥接。

大输入用例可用 `tiktoken` 0.12.0 的 `o200k_base` 复核：`len(enc.encode_ordinary(" 世界" * 1_000_000)) == 1_000_000`，`len(enc.encode_ordinary(" transportation" * (1 << 20))) == 1_048_576`。仅计输入正文，不含协议封装；测试校验每次发送的输入原文和模拟 usage，不证明特定供应商的实际分词、上下文或费用。

这些测试的 durable repositories 是替身；计费命令不是 PostgreSQL 实际扣款凭证，miniredis 不是生产 Redis。没有真实供应商 Key、模型额度或线上修改。

体验台（仅显式 opt-in，测试默认跳过）：

```sh
SUB2API_PLAYGROUND_ADDR=127.0.0.1:18445 go test -tags=unit ./internal/server -run '^TestGroupFailoverPlayground$' -count=1 -timeout=0
```

Windows PowerShell 可先设置 `$env:SUB2API_PLAYGROUND_ADDR='127.0.0.1:18445'` 再执行 Go 命令。打开日志中的 loopback URL（上述命令为 `http://127.0.0.1:18445`）。页面可切换本地无账号、HTTP 400/429/503、所有组 503、撤销 Key、工具及续接。切换开关对比第一组 A 失败但 B 可用、A/B 都失败、A 配同号重试三个场景：开启时优先第二组，关闭时保留第一组内原行为。表格显示真实模拟上游接收的账号 ID。新增“会话粘性”场景：一次点击连续发送两条相同会话请求，首条在第一组及第二组第一个账号失败后由第二组第二账号成功；第二条先让所有账号恢复，仍验证只调用原成功账号。JSON/SSE 都可对比，开关关闭保留原有路由流程。

只监听 loopback，并校验 Host/Origin/随机 token。一次只执行一个场景；取消后等待 worker cleanup 完成再释放 busy。捕获 request/global usage/Gin recovery；停止时 drain workers，超时明确失败。关闭浏览器不停止服务，可使用页面停止按钮。

## 验证限制与既有失败

实现基线为 `production` 的 `a2f36b52dff6d5e4438980a2de3eb75400e255e2`（v2.32.3）。扩展前的定向回归、149 项前端测试、前后端构建和嵌入构建已通过；这些历史结果不自动证明扩展后的版本通过。扩展后的实际检查结果以 PR 的验证清单为准。

完整 handler/service 套件**并非全通过**：

- `TestAnthropicCompatStream_EmptyMaxTokensValidation` 断言失败；
- `TestOAuth429WeeklyOnlySequentialCache` 多个子例期望 `[]bool{false}` 而实际 nil；
- `TestIssue578ExplicitRefreshWinsDelayedHeader` 期望 100，实际 95。

上述三类断言在干净同版本基线复现。完整套件还出现过四分钟 package timeout；原活动路径包含 `TestIssue600InitialIdentityPolicy/ctx_pool/false/header_body_conflict`，超时归因未完整确认，不能声称都是基线问题。

真实 Redis/PostgreSQL 资金 lease 清理、分布式/负载、`-race`、所有适配器及任意 child-only cancellation 未全面验证。本 PR 不是完整生产部署验收。
