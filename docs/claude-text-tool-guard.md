# Claude 工具调用文本防护

原生 `/v1/messages` SSE 有时将工具调用输出为独立的文本块，例如 `<tool_calls>[{"name":"Bash","arguments":{...}}]</tool_calls>`，随后返回 `end_turn` 或没有对应工具块的 `tool_use`。这时客户端没有可执行的原生工具调用，容易把任务当作已结束。

本补丁在 Anthropic 普通转发和 API Key passthrough 的流式路径增加检测。实际出站模型名包含 `claude` 且声明了带 `input_schema` 的客户端工具时启用；仅检查文本块第一个非空白位置的 `<tool_calls>` 标签，后接数组、首个对象的 `name` 和 `arguments` 对象开头，并要求工具名存在于本轮声明中。检测跨 SSE 分片，不解析或修复命令参数。

检测使用已通过校验的 JSON 事件类型，标准同名 `event:`、省略 `event:` 和既有的 `event: message` 别名行为一致；事件名与 JSON 类型冲突仍按协议错误处理。Vertex service_account、Bedrock 和其他协议转发不启用本检测。

疑似前缀暂存，确认命中后不再交付该文本块及后续内容。收到终止原因或 `message_stop` 时发送 `error.type=tool_call_markup_as_text`，不交付成功终态；已有用量继续保留，Ops 按失败记录。若先遇到上游错误、EOF 或超时，沿用原有错误路径。已经交付的文字或原生工具块不能撤回，也不自动重放请求。

暂扣或抑制内容期间，已配置的下游保活继续使用中立 `ping`，不会给尚未交付的文本块合成 delta。错误帧写入或 flush 失败时保留已观测用量并标记客户端断开，不再补发或重放。

普通说明文字、Markdown 围栏/引用、原生工具参数、未声明的工具以及没有工具的请求继续透传。前缀判断只保留最多 1 KiB 文本，待定帧最多 64 KiB / 128 帧；超限按普通文本释放。参数字段顺序不同、标签出现在普通段落中、非流式响应和其他协议入口不在本次范围。

连接可写时客户端会收到明确的中断错误，而不是静默正常结束。补丁不会把正文升级为可执行操作，也不保证客户端自动续跑。若用户刻意要求在独立文本块开头输出同形工具示例，仍可能命中；将示例放在代码围栏或说明段落中可避免这种歧义。

回归位置：`backend/internal/service/gateway_tool_markup_guard_test.go`。用例通过两种实际出站请求构造和流转发路径覆盖合法/缺括号的调用文本、分片、`end_turn`/`tool_use`/`max_tokens`、前置普通块、正常工具、代码示例、无工具、EOF、用量、Ops 失败与缓冲上限。测试数据均为合成内容，不重放客户会话。

`backend/internal/service/gateway_tool_markup_guard_delivery_test.go` 补充两条 reader 的等待保活、pending/rejected 阶段取消、终态错误 Write/FlushError 故障和 middleware flush 边界，以及事件命名、上游错误和超时对照。这是回归源码范围说明，实际执行结果以对应提交的验证记录为准。
