# API Key 跨分组故障转移（实验性，默认关闭）

管理员开关 `api_key_group_failover_enabled` 需同时开启 API Key 多分组。缺失、非法值及设置读取失败均按关闭处理；更新接口省略该字段保留原值。缓存最长约 5 秒。它独立于质量路由，不复用 `fallback_group_id`，不加入 public settings。

管理员新功能提示登记为 `NEW_FEATURE_NOTICES.groupFailover` / `api-key-group-failover-v1`，展示在设置页“功能开关”页签旁和跨分组故障转移设置标题。两处共用同一 ID，点击任一处即同步隐藏，按当前浏览器/管理员 localStorage 持久化，不影响其他功能提示。`SettingsView.spec.ts` 覆盖旧提示 A 已关闭、新提示 B 两入口同步关闭并重新挂载持久化，以及独立提示 C 仍可见；不承诺跨浏览器或服务端同步。

## 重要：可用性优先，不保证仅执行一次

此实现扩展了 #1445 最初的发送前范围：**除本地无可用账号外，也允许尚未向客户端输出的上游失败请求跨组重放。** 不应把启用此功能描述为“发送前安全重试”。

- **先换本组其他可用账号，再换组**。有合格的备选分组时，遇到可重试的上游 HTTP 4xx/5xx、流内失败、连接错误、EOF 或既有超时，先排除故障账号，按原有换号预算重新调度。例如 A1 报错、A2 正常，直接由 A2 完成；A 组只有 A1 可用且它失败，或 A 组已无可用账号、换号预算已耗尽，再试 B 组。不会为了池模式或换会话而先回打 A1。最后一个可路由组保留原有同号重试和换号兜底。服务层协议兼容处理仍可能先运行。
- 判断发生在网关处理失败时，不等日志入库。“使用记录 → 错误请求”可保留失败尝试，即使同一逻辑请求后来成功；历史错误不会重新执行。不能仅从最终 HTTP 状态或错误字符串推断上游失败。
- 上游收到 POST 后，即使断线、超时或报错，也可能已处理请求或产生费用。跨组重试可能重复执行并产生额外上游费用；本地无 usage 记录不证明供应商未收费。
- 现有已提交响应头超时的附加计费次数跨新鉴权尝试保留，不因切组清零。普通无用量错误不新增本地成功账单；有部分结果/用量时不跨组。
- **没有固定分组数上限**。只在请求开始时已绑定且当前仍获授权、支持该模型和请求的 OpenAI 分组中选择，不回访旧组，不并行发送。候选耗尽、客户端取消或失去重放资格即停止跨组。容量探测只是快照，下一轮可能因权限或容量变化而无法选组。
- **跨组不设倒计时**。慢本身不触发切换。已有的排队、首字、响应头、流空闲、上传和输出前总预算等限制继续生效，其中上传超时和输出前总预算耗尽不重放。未开启站点首字超时时，跨组不会替它设置超时。站点 `max_timeout_switches` 由整条请求共用，切组不重置。用完后不再因这条首字规则提前切换，明确的上游故障仍可恢复。该计数与已提交响应头超时的附加计费次数分开，单纯触发站点首字超时不新增此项费用。
- 流式请求仍有备选组、无有效进展且可重放时，暂缓会提交响应的网关心跳。客户端或代理可能先断开，断开后不再发起新尝试。已有用量或有效输出、只剩最后一组或探测无其他可用组时，不再因跨组而暂缓心跳。

## 请求边界

普通 HTTP POST：`/v1/responses`、`/responses`、`/backend-api/codex/responses`、`/v1/chat/completions`、`/chat/completions`，JSON 或 SSE。仅接受精确路径，无 query 或编码路径。请求必须能独立处理、为白名单内且无重复键的文本 JSON。允许明确的客户端会话标签、字符串 `prompt_cache_key` 和客户端 `function` 声明；标签只用于路由，不代表上游状态所有权。

**跨组重放不另设请求体大小上限。** 请求体大小由网关入口限制；超过入口上限仍按原规则拒绝。入口接受后，初次校验从共享请求体内存预算中为解码与副本额外申请正文大小的 4 倍，校验后跨尝试只保留一份原文。Responses 正文未变化时复用校验结果；正文被改写时，重新申请解码空间并复验。重放预算不足时不启用跨组，保留原有组内处理。JSON 结构校验与模型上下文限制不变。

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
- 后续请求在重新鉴权和分组权限/订阅/模型检查后，优先成功组及成功账号；即使原组恢复、倍率变低或质量评分改变也不主动切回。仍复用原账号调度准入、限流、冷却与有界排队规则；本次可重试失败先尝试本组其他可用账号，只有完整成功才更新绑定。
- 不依赖质量路由开关；关闭跨组开关后保留原有路由行为。绑定过期或 Redis 不可用时按现有规则重新选路；缓存故障时不依据未知状态覆盖旧绑定。
- 如果 Key 绑定了配置中的严格会话绑定组（`strict_session_affinity_group_ids`），整条请求保留原来的所有权/路由逻辑，不开启本功能；不以成功后可移动偏好替代原有发送前的严格账号声明。
- 这是**路由粘性**而不是模型缓存，也不会迁移或保证供应商缓存。`previous_response_id`、加密 owner item、托管工具/工具结果、媒体、WebSocket 等仍不跨组；无显式 ID 的请求仍按原有规则独立选组。

## 实现与计费

1. 外层 HTTP coordinator 保存受限原始 body，每组使用新的 HTTP request 与 Gin context。重试只在上一轮 `ServeHTTP` 全部 unwind 后发生，不在 handler 内修改 `apiKey.GroupID`。
2. 每次跨组重试 uncached 读取 Key（同组换号不重走整条鉴权链），重查开关、组授权、订阅/余额/平台配额、模型与路由政策；`BillingGroups` 快照不是准入凭据。Key 被撤销或身份变化立即拒绝。
3. Key/user 槽位先于 account。真实选号无可用账号时可切组；Responses 首次预选可早于资金预留，Chat 已建立的预留必须先释放。不依赖可能过时的容量 probe 作为准入凭据。
4. Forward 仅暂存有界终止错误（≤16 KiB）；判定本次传输失败、无输出与用量且账务状态明确后，先由原调度器排除失败账号并重选。只有本组耗尽才签发跨组凭据。成功流不缓存。每次新账号 Forward 及实际 egress 准入前清空传输观察，避免前一次网络错误为后一次本地拒绝提供资格。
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

`same_group_second_account_recovers` 和 `same_group_before_pool_retry` 覆盖组内恢复；`only_eligible_account_then_next_group` 和 `single_pool_account_switches` 覆盖只有一个可用账号；`two_header_timeouts_before_next_group` 核对两次已提交的响应头超时计费。`TestGroupFailoverSlowFailuresSwitchWithoutGroupTimer` 使用虚拟时间令每组等待 65 秒才失败。`TestGroupFailoverPythonSDKLiveHTTP` 覆盖真实 HTTP 慢成功、慢失败、客户端取消与末组心跳；设置 `SUB2API_TEST_PYTHON` 指向已安装 `openai` 的 Python 才会执行真实 SDK 子例。

`above_former_replay_limit` 和 `stream_above_former_limit` 验证超过旧阈值的 Responses 与 Chat 请求首组 502 后，第二组收到完整输入。`above_ingress_limit` 验证入口超限时返回 413 且不访问上游；`insufficient_replay_memory` 验证剩余预算不足时仅在组内恢复。

大输入用例可用 `tiktoken` 0.12.0 的 `o200k_base` 复核：`len(enc.encode_ordinary(" 世界" * 1_000_000)) == 1_000_000`，`len(enc.encode_ordinary(" transportation" * (1 << 20))) == 1_048_576`。仅计输入正文，不含协议封装；测试校验每次发送的输入原文和模拟 usage，不证明特定供应商的实际分词、上下文或费用。

这些测试的 durable repositories 是替身；计费命令不是 PostgreSQL 实际扣款凭证，miniredis 不是生产 Redis。没有真实供应商 Key、模型额度或线上修改。

体验台（仅显式 opt-in，测试默认跳过）：

```sh
SUB2API_PLAYGROUND_ADDR=127.0.0.1:18445 go test -tags=unit ./internal/server -run '^TestGroupFailoverPlayground$' -count=1 -timeout=0
```

Windows PowerShell 可先设置 `$env:SUB2API_PLAYGROUND_ADDR='127.0.0.1:18445'` 再执行 Go 命令。打开日志中的 loopback URL（上述命令为 `http://127.0.0.1:18445`）。页面可切换本地无账号、HTTP 400/429/503、所有组 503、撤销 Key、工具及续接。切换开关对比第一组 A 失败但 B 可用、A/B 都失败、A 配同号重试三个场景：开启时先换本组 B，B 也失败才换组；关闭时保留原有同号重试，不跨组。表格显示真实模拟上游接收的账号 ID。新增“会话粘性”场景：一次点击连续发送两条相同会话请求，首条在第一组及第二组第一个账号失败后由第二组第二账号成功；第二条先让所有账号恢复，仍验证只调用原成功账号。JSON/SSE 都可对比，开关关闭保留原有路由流程。

只监听 loopback，并校验 Host/Origin/随机 token。一次只执行一个场景；取消后等待 worker cleanup 完成再释放 busy。捕获 request/global usage/Gin recovery；停止时 drain workers，超时明确失败。关闭浏览器不停止服务，可使用页面停止按钮。

## 验证限制与既有失败

实现基线为 `production` 的 `a2f36b52dff6d5e4438980a2de3eb75400e255e2`（v2.32.3）。扩展前的定向回归、149 项前端测试、前后端构建和嵌入构建已通过；这些历史结果不自动证明扩展后的版本通过。扩展后的实际检查结果以 PR 的验证清单为准。

完整 handler/service 套件**并非全通过**：

- `TestAnthropicCompatStream_EmptyMaxTokensValidation` 断言失败；
- `TestOAuth429WeeklyOnlySequentialCache` 多个子例期望 `[]bool{false}` 而实际 nil；
- `TestIssue578ExplicitRefreshWinsDelayedHeader` 期望 100，实际 95。

上述三类断言在干净同版本基线复现。完整套件还出现过四分钟 package timeout；原活动路径包含 `TestIssue600InitialIdentityPolicy/ctx_pool/false/header_body_conflict`，超时归因未完整确认，不能声称都是基线问题。

真实 Redis/PostgreSQL 资金 lease 清理、分布式/负载、`-race`、所有适配器及任意 child-only cancellation 未全面验证。本 PR 不是完整生产部署验收。
