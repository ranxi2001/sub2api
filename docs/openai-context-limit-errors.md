# OpenAI Responses 上下文超限错误

上游可能以 HTTP 502 返回 `context_length_exceeded`，也可能在 HTTP 200 SSE 中发送同类 `response.failed` / `error`。普通 Responses、透传模式及非流式 SSE 转 JSON 现在将明确识别的上下文超限默认返回为：

```json
{"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"Input exceeds the model context window"}}
```

HTTP 状态为 400。客户端应压缩历史、减少输入，或选择具备足够上下文能力的模型。重复提交同一请求不会增加模型的上下文上限。

沿用已有识别规则，仅检查结构化错误字段和非 JSON 错误文本；JSON 中回显的输入不会触发转换。普通路径的显式错误透传规则仍可覆盖默认响应。已有 compact 回退先于此转换执行；明确上下文超限不会因本次改动触发账号冷却或换号。

compact 心跳已发出时，HTTP 状态无法改成 400，继续以 SSE `response.failed` 和 `context_length_exceeded` 结束，避免在流末尾追加 JSON。其他已经开始的流式路径保持现有行为。

运维记录保留真实上游 HTTP 状态及请求 ID，新生成的规范化 400 归为 `context_limit` 请求限制，不计入上游故障/SLA 失败。未回填历史 502，不变更数据库结构，不新增配置。此修复只改善错误表达和分类，不提升实际模型上下文容量。

Chat Completions 转 Responses 时，上游即使只在错误对象中给出完整提示 `Your input exceeds the context window of this model. Please adjust your input and try again.`，也会返回 HTTP 400 和 `context_length_exceeded`。已有 SSE 错误透传规则仍可覆盖客户端看到的状态、类型和文案；SLA 按实际错误归属计算。若客户端已收到 SSE 响应头，网关发送错误帧和 `[DONE]`。已确认的输入超限归于客户端，排除在 SLA 及账号 HTTP 错误率统计之外。监控保留上游实际 HTTP 状态，普通 502 仍计入服务错误。

若拒绝前上游已计量，明细保留用量和费用。新写入的这类用量行通过 `usage_logs.sla_excluded` 从成功请求数中排除；迁移默认值为 false，旧用量不回填。

## Claude 原生 Messages 的 HTTP 上下文错误透传

Claude `/v1/messages` 的上下文拒绝仍由上游返回后识别。本站不会在这条路径自行计算输入 Token，也不会提高供应商的上下文上限。

原来的专用拦截器把错误替换成固定文案，并先于错误透传规则返回。现在拦截器会用账号平台、真实上游 HTTP 状态和原始错误体匹配管理员已有的错误透传规则：

- 未命中规则：继续返回默认 400、`invalid_request_error` 和 `context_length_exceeded`。
- 命中且启用错误信息透传：保留脱敏后的上游 `message`、标量 `type/code/param`。例如 `prompt is too long: 215123 tokens > 200000 maximum` 中的数量可以直接看到，超出量为 15123 Token。以上为虚构示例。
- 状态码透传、自定义状态码、自定义文案和跳过监控沿用命中的规则。上游把上下文拒绝包装成 502 时，开启状态码透传会保留该 502，但仍作为请求限制处理，不进入账号重试或切号策略。
- 已开始的 SSE 保留已发送的 HTTP 状态，以一个 `event: error` 结束，错误标记记录规则选择的逻辑状态。

启用监控时，Ops 保留最终上游实际状态和脱敏后的错误字段；自定义客户端文案不会覆盖这些诊断信息。不会保存整个响应中的回显输入或任意扩展字段，账号凭据、配置的上游域名和敏感 URL 参数按现有脱敏逻辑处理。上游没有提供数量时，不推算或补造 Token 数。

此修改覆盖 Claude 原生 Messages 的 HTTP 上下文拒绝。413 请求体过大、上游已经开始的 SSE 错误事件，以及 OpenAI/Chat Completions 的独立兼容路径保持原有处理。没有新增配置或数据库迁移；需要部署包含此修复的应用产物，单独开启规则不能修复旧二进制。历史错误被替换掉的内容无法回填。
