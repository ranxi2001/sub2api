# Anthropic Messages 完全透传

Anthropic API Key 账号的 `extra.anthropic_passthrough: true` 开启原生 Messages payload 透传，默认关闭。此修复不新增开关或修改任何线上账号。客户端必须发送供应商实际支持的 upstream model；账号模型映射不会替换请求 body 的 model。渠道、API Key 或 composite 路由若要求改写模型，须先使策略与客户端实际模型一致；不通过忽略既有策略绕过权限。

实际入口是 `GatewayHandler.Messages → GatewayService.Forward`，包括路由到该 handler 的 `/v1/messages` 和 Messages 别名，以及源账号明确开启此开关、经授权构造 Anthropic API Key 视图的 gateway protocol 账号。resolver 为选择传输而自动设置的 view flag 不算用户开启，未开启的 Gateway 继续原模型映射、预热拦截和错误/恢复行为。OpenAI Chat/Responses 协议转换、其他供应商 native handler、OAuth/Setup Token、Bedrock、Vertex 和 `/messages/count_tokens` 不属于此修复；其旧 guards 保持原路径。

允许的请求保持原 payload bytes：空文本、web-search 历史、context_management、tools、未知字段、数字表示、空白及 model 都不修改。解压和宽容 JSON 解析只用于旁路路由/安全检查，出站保留原压缩实体和 Content-Encoding。上游响应也通过专用 context flag 禁用 repository 的显式解压；gzip（包括非法 gzip）按原实体交付，普通请求继续解压。HTTP 传输分块、TLS/TCP 字节及 header 大小写不承诺一致；必要的上游认证和 hop-by-hop header 处理仍执行。不会把上游凭据、Cookie 回传客户端。

响应按读取到的 chunks 直接交付，SSE 的注释、id、多行 data、CRLF、未知事件、非法 JSON、缺失 message_start/content/usage/message_stop 均不触发本地语义错误、补帧或 terminal 暂扣。非流式 JSON 不重排，非 JSON 也直接交付。除下述 403 拦截外，上游非 2xx status/body 原样交付，不执行本地 413 文案替换或错误规则映射；不会因网络失败或客户端取消重放 POST。流式请求随客户端取消终止。非流式请求已发出且 `gateway.non_stream_client_disconnect_timeout` 大于 0 时，客户端断开后停止向客户端写入，保留并发槽位，最多等待配置的秒数读取上游最终用量；仅对成功且用量完整的响应结算。配置为 0 时立即取消。用户排队前，只有已知全部候选均明确开启透传时才关闭 keepalive；选定透传账号后，账号/串行队列也不发本地 ping。普通或混合候选组保持原 keepalive 即时交付。混合候选组若已发 ping 后才选到透传账号，会在 POST 前明确拒绝，不能撤回已发前缀或悄悄切回兼容模式。

### HTTP 403 与账号切换

网关在写出响应头前检查 HTTP 403 的前 64 KiB，支持未压缩和 gzip 响应。已有的会话拒答封禁仍按原开关处理。只有完整的 New API 错误明确表示执行前预扣失败时，网关才会在现有切号次数限制内选择其他可用账号。以下是合成示例。

```json
{"error":{"type":"new_api_error","message":"预扣费额度失败, 用户剩余额度: ＄0.12, 需要预扣费额度: ＄1.23"}}
```

- 本次请求跳过该账号，即使其他候选发生 503 退避也不会重选。后续独立请求仍可正常选号。备用账号按自身配置处理请求，透传账号继续保留原始请求字节。
- 备用账号成功时仅返回它的响应。无备用账号、切换次数耗尽或所有候选都明确拒绝预扣时，客户端收到通用 502 `upstream_error`，上游状态和尝试原因留在运维日志中。
- 对检查范围内命中既有敏感文案规则、但无法确认在执行前被拒的 403，网关只返回通用 502，不重发请求。普通权限 403 保持原样。内容不完整、超限、带用量、编码未知或已开始输出的响应均不会触发这项切换。HTTP 200 的流内错误也不触发。
- 已确认的预扣拒绝不生成成功用量记录。无法确定用量的敏感拒绝继续沿用原有在途预留过期策略。

### 按账号或分组放行指定 Beta

管理员在「系统设置 → 网关服务 → Beta 策略」中找到目标 Beta，展开账号或分组放行白名单，按名称搜索并勾选，点击该卡片下方的保存按钮。两个名单默认都为空，沿用原策略。只想给一个上游账号放行时，仅勾选该账号，分组留空。

1. 网关先按账号类型、模型白名单和未匹配模型的回退动作计算本条规则。
2. 仅当结果为过滤时，当前账号或本次实际调度分组命中任一名单即可跳过本条过滤。重试或跨组降级后重新判断。共用账号绑定的其他分组不参与匹配。没有调度分组的账号直测只匹配账号。
3. 明确拦截及其他规则仍然生效。完全透传请求只要还带有需要过滤的 Beta，仍会在发送前返回 400。名单不会补发请求头、开启上游功能或改变计费。仅对已验证兼容的线路放行。

管理员接口 `GET/PUT /api/v1/admin/settings/beta-policy` 的每条规则增加可选正整数数组 `allow_account_ids` 和 `allow_group_ids`。两者取并集。更新时用 `[]` 清空对应名单。旧客户端省略字段时，同一 Beta 和作用域只有一条旧规则才会保留该字段。名单沿用现有设置存储，无需数据库迁移。

### 准入和计量

认证、账号/分组权限、余额、配额、并发、管理员停用、模型许可、重复关键字段、长上下文和安全检查仍执行。需要改写 payload 的强制 effort 策略、需要暂扣响应结算的 probe penalty，以及要求过滤客户端 beta 的策略与完全透传冲突时，在上游发送前明确拒绝。完全透传不执行 Claude Code mimic/identity strip、工具文本恢复、web-search 模拟等兼容改写。

Usage 仅旁路采集，单个 SSE 事件或非流式 body 的观察预算为 1 MiB，超限不限制响应交付。逐字段保留有无计量：字段缺失表示未知，显式零仍是零；input-only、output-only、cache-only 不丢弃已知计数。`message_start` 的初始 output=0 不代表最终零消耗，缺少增量计量时标记 `UsageIncomplete`；没有任何计量则为 `UsageUnavailable`。完整计量进入现有账务路径；部分/未知计量写 `gateway.upstream_usage_unsettled` 结构化诊断（已知字段与未知状态），不创建假零/完整成功账单。HTTP 非 2xx 即使 body 含完整 usage，也禁止成功结算。现有在途预留保留到配置的 TTL，停止续期，余额/欠费准入保持有效；这不是永久债务追踪或未知消耗补算机制，尚需按供应商账单人工核对。真实显式零与未知不同。 完全透传计量只投影经过精确整数解析的原生字段，不使用兼容 parser 的 aliases、负值截断或 TTL 总量补算。任何出现的非法原生计数（包括 null、字符串、分数、越界值）、非法 cache_creation 容器、cache 总量与 TTL 分项矛盾、计数求和溢出都会将本次计量永久标记为不可完整结算；此前合法的已知字段继续保留用于部分用量诊断。后续合法帧不能抹去该标记。该标记只影响账务，不改变 payload、终态或 POST 次数。

回归源码：`gateway_anthropic_true_passthrough_test.go` 使用真实 handler、调度和本地 HTTP upstream；`gateway_anthropic_payload_test.go` 覆盖被动计量、未知账务和余额预留。远端 `Anthropic payload passthrough` 工作流在固定 production 基线仅叠加 tracer 取 RED，在候选 SHA 执行 production build 和带 race 的 GREEN；主 CI 继续运行已有断言。`anthropic_precharge_failover_test.go` 和 `anthropic_precharge_test.go` 覆盖 403 切号、用量归属及脱敏边界。
