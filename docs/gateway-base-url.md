# 网关 Base URL 容错

推荐 Anthropic SDK / Claude Code 使用 `https://your-gateway.example`，OpenAI SDK 使用 `https://your-gateway.example/v1`。Gemini 保持明确的 `/v1beta` 路径。反向代理须把原始请求交给应用；代理自行拒绝或重定向的请求无法在应用层修复。

应用在 Gin 匹配路由前默认启用以下兼容，无新增设置：

| 客户端路径 | 已注册且方法一致时的目标 |
| --- | --- |
| `/messages` | `/v1/messages` |
| `/chat/completions` | `/v1/chat/completions` |
| `/v1/v1/responses` | `/v1/responses` |
| `/v1/v1//messages/` | `/v1/messages` |
| `/antigravity/v1/v1/messages` | `/antigravity/v1/messages` |
| `/backend-api/codex/v1/responses` | `/backend-api/codex/responses` |

只对白名单协议路径进行别名处理，目标路径必须存在于实际路由表。HTTP 方法、query、headers、body 保持不变，请求只进入一次原路由的鉴权、限制、调度和计费链；不重定向 POST，不重试，不增加一次上游请求。SSE 的 Flush 与 WebSocket 的 Hijack 接口保持原样。

不会更改 `/api/v1`、管理接口、内部接口、静态资源、SPA 页面（包括 `/usage`）、任何含 `/v1beta` 的路径，也不会将缺版本路径推断为 Gemini 路径。未知路径保持原来的路由处理；重复 `/v1` 的未知端点可在 Gin 404 链内返回 `gateway_path_not_found` 提示。原始路径保存在请求 context 和访问日志的 `gateway_original_path` 中，别名诊断不记录 query 或 body。

拒绝将百分号编码、非空 RawPath、`.` / `..`、反斜杠、控制字符或混合版本解释为别名，交给现有路由和安全链处理。不会修复路径穿越，也不会折叠模型 ID 或 Responses 子路径里的版本段。超过 2048 字节或超过 16 个版本段不规范化。非网关路径保留原有尾斜杠、404、CORS 与 SPA 行为。

此改动无数据库迁移；回滚代码后，依赖这些别名的客户端会恢复原来的 404 或尾斜杠重定向行为。测试覆盖真实路由和鉴权失败契约，以及离线 SSE/WS 接口保留；不代表已完成真实供应商、付费请求或生产验证。

实现复用自 [kiss-kedaya/sub2api](https://github.com/kiss-kedaya/sub2api) 的 #569、#578、#579、#587、#612 和 #876；来源 commit 与本 fork 的范围调整记录在 PR 中。
