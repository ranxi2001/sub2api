# Claude 工具调用文本防护

原生 `/v1/messages` SSE 有时将工具调用输出为独立的文本块，例如 `<tool_calls>[{"name":"Bash","arguments":{...}}]</tool_calls>`，随后返回 `end_turn` 或没有对应工具块的 `tool_use`。这时客户端没有可执行的原生工具调用，容易把任务当作已结束。

本防护仅作用于 Anthropic 非完全透传的流式路径。开启 `anthropic_passthrough` 后不检测、不修复、不抑制输出，见[完全透传说明](anthropic-passthrough.md)。实际出站模型名包含 `claude` 且声明了带 `input_schema` 的客户端工具时启用；仅检查文本块第一个非空白位置的 `<tool_calls>` 标签，后接数组、首个对象的 `name` 和 `arguments` 对象开头，并要求工具名存在于本轮声明中。检测跨 SSE 分片，不解析或修复命令参数。

检测使用已通过校验的 JSON 事件类型，标准同名 `event:`、省略 `event:` 和既有的 `event: message` 别名行为一致；事件名与 JSON 类型冲突仍按协议错误处理。Vertex service_account、Bedrock 和其他协议转发不启用本检测。

疑似前缀暂存，确认命中后不再交付该文本块及后续内容。收到终止原因或 `message_stop` 时发送 `error.type=tool_call_markup_as_text`，不交付成功终态；已有用量继续保留，Ops 按失败记录。若先遇到上游错误、EOF 或超时，沿用原有错误路径。已经交付的文字或原生工具块不能撤回，也不自动重放请求。

暂扣或抑制内容期间，已配置的下游保活继续使用中立 `ping`，不会给尚未交付的文本块合成 delta。错误帧写入或 flush 失败时保留已观测用量并标记客户端断开，不再补发或重放。

普通说明文字、Markdown 围栏/引用、原生工具参数、未声明的工具以及没有工具的请求继续透传。前缀判断只保留最多 1 KiB 文本，待定帧最多 64 KiB / 128 帧；超限按普通文本释放。参数字段顺序不同、标签出现在普通段落中、非流式响应和其他协议入口不在本次范围。

连接可写时客户端会收到明确的中断错误，而不是静默正常结束。补丁不会把正文升级为可执行操作，也不保证客户端自动续跑。若用户刻意要求在独立文本块开头输出同形工具示例，仍可能命中；将示例放在代码围栏或说明段落中可避免这种歧义。

回归位置：`backend/internal/service/gateway_tool_markup_guard_test.go`。用例通过两种实际出站请求构造和流转发路径覆盖合法/缺括号的调用文本、分片、`end_turn`/`tool_use`/`max_tokens`、前置普通块、正常工具、代码示例、无工具、EOF、用量、Ops 失败与缓冲上限。测试数据均为合成内容，不重放客户会话。

`backend/internal/service/gateway_tool_markup_guard_delivery_test.go` 补充两条 reader 的等待保活、pending/rejected 阶段取消、终态错误 Write/FlushError 故障和 middleware flush 边界，以及事件命名、上游错误和超时对照。这是回归源码范围说明，实际执行结果以对应提交的验证记录为准。

## 可选当前轮次恢复（#1054）

在指定 Anthropic API Key 账号的 `extra` 中设置 `claude_tool_text_recovery: true` 可开启恢复，默认关闭。通过正常管理 API 编辑 `extra` 时须保留该账号其他字段。本次没有新增 UI；关闭此字段即可恢复既有防护行为，无数据库迁移。

只作用于出站模型名含 `claude` 的原生流式 `/v1/messages`，仅覆盖非完全透传的普通转发；`anthropic_passthrough=true` 时不启用恢复。请求必须声明客户端 JSON Schema 工具；服务端工具、延迟加载工具、其他平台、非流式、Vertex/Bedrock 不启用。开启时也禁止签名重试将客户端工具历史降级成普通文字，thinking 整流仍沿用既有处理。

本轮 SSE 在真实交付前暂存，默认最多 1 MiB、16,384 个事件和 300 秒；每 10 秒发 SSE 注释保活，并保留配置的上游读间隔超时。额外请求的响应头等待也最多 300 秒且持续保活。正常原生工具一出现就释放暂存并退出恢复；超限或等待预算用完也释放原始字节并永久放弃本轮重试资格。已经交付真实消息、上游传输失败、事件生命周期不合法、安全拒绝、max_tokens 或客户端取消都不作为透明重试触发条件。读取 goroutine、源 body 和取消订阅由同一 reader 管理，释放缓存时不丢预读字节。

对完整独立 `<tool_calls>` JSON 文本块，检查整个调用数组、工具声明、tool_choice、并行限制和参数 schema；只接受 `name`/`arguments` 两个字段，字段顺序不限。拒绝重复 JSON 键、未知工具、非法参数、外部 schema、过深结构或极端数字，不执行字符串命令、不猜测修补参数。合法块替换成原生 `tool_use`/`input_json_delta`/`content_block_stop`，重新分配 block index 和工具 ID，保留同条响应的 message ID、思考/签名、其他文字和用量，终态改为 `tool_use`。多个块必须全部合法才转换。

格式损坏时，只有整个响应完整收完且没有任何真实消息/工具交付，才向同账号重发一次被接受的 wire 请求。保留此前 tool_use/tool_result 历史，不加入坏 assistant 回答；两次输出不拼接成一个 message，不自动执行或重放过去工具。再次返回正常原生调用或可恢复文本时交付恢复结果；仍损坏则错误终止。不是“让模型一定生成正确内容”的保证。

Ops/journal 使用固定的 `tool_text_recovery` / `anthropic.tool_recovery_attempt` 分类记录恢复动作及每次已观测 token，不记录工具参数。客户用量沿最终交付 attempt 计账，平台承担被丢弃 attempt 的成本；该 attempt 的 usage 单独保留在诊断中，不伪装为零。重试没有拿到响应时保留已观测第一轮 usage；最终流中断只保留实际观测用量。没有按两次生成重复扣客户账的额外逻辑。

已发送的内容或原生调用仍不可撤销。恢复仅对明确启用的可信供应协议使用，用户刻意让独立文本块输出同形调用示例仍有歧义；围栏和有说明前缀的示例维持普通文字。总延迟、上游额外成本和供应商身份约束需在获授权灰度时观察。

回归源码：`claude_tool_recovery_test.go`、`claude_tool_recovery_delivery_test.go`。覆盖完整调用恢复、损坏后仅重试一次、保留历史和 call/result 续接、合法示例、无工具/非目标协议、重复键/schema/工具选择、原生混合路径、拒绝/缺终态、保活/取消、Write/FlushError、超限释放和已交付不重试。使用合成响应，不重放客户正文；具体通过状态以 PR 最终 head 的 CI 为准。
