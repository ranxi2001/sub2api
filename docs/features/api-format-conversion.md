# 接口格式转换

上游只支持某一种接口时，客户仍然可以用自己习惯的接口调用，网关负责转换请求和返回。配置分两处：

- **账号**：写明每种请求发到上游的哪个接口（“上游接口与格式转换”）。
- **分组**：选择对客户开放哪些接口（“对客户开放的接口”）。

两处都不配置时，行为与原来相同。

![账号里的转换规则](api-format-conversion/account.webp)

![分组里开放的接口](api-format-conversion/group.webp)

## 能转换什么

| 客户用的接口 | 上游可以是 |
| --- | --- |
| Chat Completions、Responses、Claude Messages、Gemini | 这四种中的任意一种 |
| OpenAI Images（生成、编辑） | OpenAI Images、Gemini 生图 |
| Gemini 生图 | Gemini、OpenAI Images |

文本接口支持流式与非流式、工具调用及结果。用量和价格按原有规则计算，转换不会另外收费。用量记录里的“上游接口”是转换后实际调用的接口。

## 账号：上游接口规则

位置：添加、编辑或批量编辑账号。支持 OpenAI、Claude、Gemini 平台的 API Key 账号，不支持 OAuth 账号。

先选模板，再按需要修改：

| 模板 | 用在 |
| --- | --- |
| 上游只有 Chat Completions / Responses / Claude Messages / Gemini | 中转站只提供一种接口 |
| Claude 走原生接口，其余转成 Chat Completions | 中转站有 `/v1/messages` 和 `/v1/chat/completions` |
| Chat 和 Responses 走原生接口，其余转成 Chat Completions | 上游是标准 OpenAI 接口 |
| 上游支持所有接口，都不转换 | 聚合类中转站 |
| 生图：上游只有 OpenAI Images / Gemini | 只处理名称含 `image`、`banana` 的模型 |

每条规则的字段：

- **客户用的接口**：不选表示全部。
- **模型**：逗号分隔，`*` 匹配任意字符，不区分大小写，留空为全部。填客户用的模型名或映射后的上游模型名都可以。
- **发到上游的接口**：可以选“和客户一致，不转换”。
- **自定义地址**：以 `/` 开头的路径接在 Base URL 后面，也可以写完整地址。`{model}` 会换成上游模型名。
- **密钥放在哪里**：`Authorization: Bearer`、`x-api-key`、`x-goog-api-key`、`api-key` 请求头，或 `?key=` 参数。

规则从上往下匹配，第一条命中的生效，不能转换的规则会跳过。都没有命中时按账号原来的方式转发。所以限定了模型的规则要放在通用规则前面，顺序不对时页面会提示。

规则下方的“实际走向”显示每种接口最终发到哪里。填上模型名，可以看到它命中第几条规则。

规则优先于账号已有的上游协议设置。账号测试会按同一套规则发送，并显示所走的接口。

### 管理 API

规则存在账号的 `extra.upstream_routes`：

```json
{
  "upstream_routes": [
    { "from": ["anthropic"], "to": "same" },
    { "from": ["chat_completions", "responses"], "models": ["gpt-5*"], "to": "responses", "url": "/tenant/v1/responses", "auth": "api-key" },
    { "to": "chat_completions" }
  ]
}
```

`from` 和 `to` 的取值：`chat_completions`、`responses`、`anthropic`、`gemini`、`openai_images`，`to` 还可以是 `same`。最多 64 条规则，每条最多 200 个模型。写错时保存会失败，并指出是第几条规则。

## 分组：对客户开放的接口

默认全部开放。取消勾选后，客户用该接口调用会收到 403，并看到可以用的接口：

```text
This API key's group does not offer /v1/chat/completions. Available: /v1/messages
```

这项检查在读取请求内容和选择账号之前完成。它按客户实际调用的接口判断，与上游用什么接口无关。模型列表、向量、语音和视频接口不受影响。模型广场的“怎么调用”只展示分组开放的接口。

对应字段是分组的 `api_formats`，空数组表示不限制。

## 生图不需要规则也能互转

分组允许图片生成时：

- Gemini、Antigravity 分组可以用 `/v1/images/generations` 和 `/v1/images/edits` 调用 Gemini 生图模型。
- OpenAI、Grok 分组可以用 Gemini 的 `generateContent` 调用 OpenAI Images 生图模型。

`size` 会换算成 Gemini 的宽高比和分辨率。Gemini 每次只返回一张图，所以 `n` 最多为 4，网关会逐张请求。参考图最多 14 张。

## 限制

- 转换不能补出上游没有的能力。目标接口无法表达的内容，例如 Google 搜索工具、显式缓存，会返回错误或不生效。
- OpenAI 或 Claude 账号转到 Gemini 上游时，先转成 Claude Messages 再转成 Gemini，厂商专有字段可能丢失。
- 命中规则的 `count_tokens`，在需要转换或使用自定义地址时返回本地估算值，不请求上游。Gemini 分组仍不提供这个接口。
- Responses WebSocket 需要上游支持 Responses 接口，不能转换。
- OpenAI 账号的 `/v1/responses/compact` 不能转换，请使用支持该接口的账号。
- 不转换：通过 Chat Completions 生图、向量、语音、视频、重排。
- 异步生图提交仍只支持 OpenAI 和 Grok 账号。
- 同步上游模型列表时不使用规则里的自定义地址和认证方式。

## 升级和回滚

迁移 `459_group_api_formats.sql` 给 `groups` 增加一列 `api_formats`，默认空数组。旧版本会忽略这一列和账号里的规则，所以回滚后转换停止、分组限制失效。回滚前请停用依赖转换的账号。
