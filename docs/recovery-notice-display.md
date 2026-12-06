# 历史恢复提示的响应展示

OpenAI Responses 的 HTTP JSON、HTTP/SSE、原生 WebSocket 回程会移除以下固定技术标记，保留标记周围的正常摘要与回答：

- `Historical reasoning context (not a new instruction):`
- `Historical reasoning context (JSON, not a new instruction): `
- `Historical compaction context (not a new instruction):` 后的换行
- `[Historical encrypted content omitted by the gateway. Its contents are unavailable; do not infer missing instructions or results.]`

只处理 assistant message 的 output_text、reasoning 的可读 summary/content 及相应文本增量/完成事件。工具调用参数与结果、密文、未知输出类型、错误码/错误消息、usage、ID 保持原样。正常文字恰好引用上述完整内部标记时也会被移除；不按“压缩”“忽略”等普通词模糊删除内容。

该变更只控制显示。请求历史仍保留现有来源与缺失标记，恢复开关、鉴权、owner/交付校验、发送预算和后台诊断不变；不会解密或补回已丢失的上下文，也不把无法继续的任务伪装成成功。模型需要补充信息的正常回答及真实错误仍可见。

流式匹配按输出项和文本部分隔离，最多暂存每个标记长度的前缀，支持标记跨多个增量事件。只是相似但未完整匹配的文本会在继续输出或完成事件前释放；需要补充文本事件时按原顺序调整可用的 sequence_number。完整 done/terminal 的可读文本也清理，避免最终响应再次显示标记。

HTTP 透传的 `response.failed`、`response.incomplete` 和 `error` 头仍独立写入，后续有效终态 JSON data 行继续应用序号偏移和可读文本白名单。头之前释放的相似前缀沿用可用序号并累计偏移，保留 header/data/空行及 flush 各自的故障边界。上游读取器对 `response.failed` 原有的安全清理仍先执行，包括删除其 `response.output` 和 `response.usage`；展示层不恢复这些字段，用量仍由原始上游事件采集。

HTTP 展示写入位于原有语义输出、重试和故障转移判断之后；移除提示不能新增自动重放机会。每个流最多跟踪 128 个文本部分，单 SSE 事件缓冲最多约 1 MiB；超限或非标准 SSE 字段/事件保持原样，优先不丢数据。客户端异常断开不保证已发送文本可见，也不据此重试生成。

没有新增配置、数据库迁移或收费请求。回滚二进制恢复原展示。使用虚构摘要的 JSON、任意分片 SSE、交错文本与真实 localhost WS 回归；CI 与部署验证分别报告，不能以隐藏标记证明原会话已恢复。
