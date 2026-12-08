# Chat Completions 缓存兼容

`/v1/chat/completions` 会根据实际上游协议转换请求。缓存字段应与目标模型协议匹配。

## Claude 上游

Chat 转 Anthropic Messages 时保留内容块上的 `cache_control`、TTL 和断点边界；system/developer、user、assistant、工具定义及工具结果的缓存标记参与转换。沿用既有的 Claude API Key 顶层自动缓存策略，可用请求顶层 `cache_control:false` 或 `cache_control:null` 退出自动注入；合法的显式 ephemeral 对象及其 TTL 继续保留。OAuth/SetupToken 沿用 Claude Code 缓存断点处理，不新增顶层自动注入。

```json
{
  "model": "claude-opus-4-6",
  "messages": [
    {
      "role": "system",
      "content": [{
        "type": "text",
        "text": "<满足模型最小缓存长度的固定前缀>",
        "cache_control": {"type": "ephemeral", "ttl": "5m"}
      }]
    },
    {"role": "user", "content": "只回复 OK"}
  ]
}
```

现有上游缓存块数量、TTL排序等限制仍然适用。缓存写入与读取会转换到Chat的 `usage.prompt_tokens_details`，分别使用 `cache_creation_tokens` / `cache_write_tokens` 和 `cached_tokens`，取决于上游返回的字段形态。

## GPT 上游

使用OpenAI的 `prompt_cache_options` 和内容块 `prompt_cache_breakpoint`。Chat转GPT-6.2 OAuth时，system内容保留在input的developer消息中，不会搬到顶层instructions；显式断点及块边界保持不变。调用方显式传入的顶层instructions仍按原语义处理。

Chat转OpenAI Responses不会传出Anthropic的cache_control扩展。旧模型继续使用原有Codex兼容逻辑；带缓存断点等元数据的块不会被当成普通字符串删除。

流式与非流式转换均读取标准上游缓存用量。流式调用方需消费最终usage事件，非流式调用方读取JSON响应中的usage。代理保留协议字段不意味着每次命中：需要满足上游模型的最小缓存长度、相同前缀、缓存有效期和路由条件；不能用缓存键或HTTP 200代替实际usage验收。
