# OpenAI API Key 的原生 HTTP 接口与 Azure 响应头

管理员可以在新建、编辑或批量编辑 OpenAI API Key 账号时分别设置这两项。旧账号沿用原设置。使用原生接口时可以保持「自动透传（仅替换认证）」关闭，继续按现有规则筛选、映射模型和计费。

## 按入站协议转发

在「Responses API 支持」中选择「按入站协议转发」。仅对确认同时支持两种接口的上游使用。此项写入 `extra.openai_responses_mode = "follow_inbound"`，优先于账号的自动探测记录。单个模型已明确指定的上游协议仍然优先。

| 客户端请求 | 上游接口 | 正文 |
| --- | --- | --- |
| Chat Completions，使用 `messages` | `/v1/chat/completions` | 保留原生 Chat 的 JSON 或 SSE，包括上游返回的审核字段 |
| Responses，使用 `input` | `/v1/responses` | 保留 Responses 路径，包括上游返回的 `content_filters` |

Chat 地址上使用 Responses 格式请求体的兼容客户端继续按请求体识别。WebSocket 和其他供应商的协议选择规则不变。保留模型映射、参数校验、并发和用量提取，流式 Chat 会向上游请求用量。若开启了独立的「自动透传」，其原有模型筛选规则仍然生效。

新模式将原生 Chat 的工具请求交给上游处理，包括 GPT-6.2 和 GPT-6.3。请事先确认模型支持相应工具。若供应商只在 Responses 上支持工具，请保留自动模式或为该模型指定 Responses。上游拒绝时使用原有错误处理流程，不因这个选项自动换协议重发。

## 透传 Azure 响应头

默认关闭。打开后写入 `extra.openai_azure_response_headers = true`。当全站 `security.response_headers.enabled` 开启时，该账号的 Chat 和 Responses 成功回包可额外放行以下六个头。

- `apim-request-id`
- `azureai-fe-offer-type`
- `azureai-fe-is-streaming`
- `x-ms-region`
- `x-ms-served-model`
- `x-ms-rai-invoked`

全站 `force_remove` 优先。关闭该项后仍遵循全站白名单。响应头会向客户端披露请求标识和部署信息，建议按需开启。上游没有返回的字段不会生成，流式与非流式可能不同。

## 验收与回退

用测试账号分别发送两种协议的流式、非流式请求。在用量记录中核对入站和上游端点、模型及用量，再对照客户端收到的响应头和正文。切回原有路由选项并关闭 Azure 响应头即可回退。批量编辑只修改勾选的项目。无需数据库迁移，升级时应等所有节点支持新选项再启用。
