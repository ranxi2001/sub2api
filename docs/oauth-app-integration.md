# 第三方 Web 应用接入 Sub2API

适用对象：有独立后端、能够安全保存客户端密钥的 Web 应用。协议为授权码 + S256 PKCE + `client_secret_basic`。这不是 OIDC，不返回 ID Token，也不使用 MCP 的发现地址或令牌。

## 登记和联调

先部署包含 `421_oauth_apps.sql` 的后端和新前端，配置站点的前端根地址（如 `https://sub.ambi.vip`），确保 HTTPS 反代同时转发 `/api/v1` 和 `/v1`。每个站点分别登记客户端。管理员在「OAuth 应用」创建应用，或用管理员登录态调用 `POST /api/v1/admin/oauth-apps`。示例为测试模板，不是已上线的客户端：

```json
{
  "client_id": "deckivo",
  "name": "Deckivo",
  "description": "生成和编辑演示文稿",
  "launch_url": "https://deckivo.ambi.vip/auth/start",
  "redirect_uris": ["https://deckivo.ambi.vip/auth/callback"],
  "allowed_parent_origins": ["https://sub.ambi.vip"],
  "display_mode": "iframe",
  "consent_mode": "confirm",
  "allowed_scopes": ["profile", "models:read", "inference:invoke", "usage:read", "balance:read", "offline_access"],
  "required_scopes": ["profile", "models:read", "inference:invoke"],
  "group_id": 3,
  "default_model": "example-model",
  "allowed_models": ["example-model"],
  "auto_create_key": true,
  "quota": 10,
  "status": "disabled"
}
```

1. 替换示例域名、分组 ID 和模型。确认联调用户有该分组资格、订阅有效、默认模型在分组目录中。不能自动切到另一个组。`allowed_models` 为空沿用分组，非空为精确模型 ID；`quota` 是每个用户在该应用的累计消费上限，使用站点账本单位，0 不限。改组、重新授权或更换专属 Key 不清零；不限额期间的消费也计入累计额。在途请求按原 Key 结算。需要首次推理时启用 `auto_create_key`，关闭时只能复用已有绑定。
2. 创建和轮换时仅返回一次 `data.client_secret`，通过部署密钥配置交给应用后端。不要提交、写日志、进入前端环境变量或通过聊天交付。轮换后立即更新后端，原密钥不再可用。仅更换或移除图标保留已有授权、令牌和专属 Key，修改其他配置会使旧授权失效；改组后历史消费保留。删除后同站点不能复用原 `client_id`，临时下线请使用停用。
3. 只允许 HTTPS 完整启动和回调地址，不带查询、片段或通配符；回调逐字匹配。内嵌时回调和启动必须同源，应用与父页分属不同来源。父来源只含协议和主机（含非默认端口），不含末尾 `/`。应用设置 `Content-Security-Policy: frame-ancestors https://sub.ambi.vip`，避免冲突的 `X-Frame-Options`。启用后等站点刷新 `frame-src` 并刷新父页面。浏览器阻止嵌入会话时使用新窗口。
4. 在系统设置的自定义菜单选择 OAuth 应用并填 `client_id`，保存的菜单值为 `oauth:deckivo`。菜单不保存启动地址和信任策略。独立应用使用 `display_mode=window`。只给经审核的自营应用设置 `consent_mode=auto`；新增权限、用户撤销后再次进入仍需确认。

### 应用图标

管理员可在「应用接入」选择内置图标，上传不超过 2 MB 的 PNG、JPEG、WebP，或填写公开的 HTTPS 图片地址。上传图片由浏览器缩放到最长边 256 像素，转为不超过 100 KiB 的 WebP。外链由用户浏览器直接加载，不要放入凭据或私人信息。

单独更新使用管理员接口 `PUT /api/v1/admin/oauth-apps/{client_id}/icon`，仅传 `{"icon":"builtin:book:#0f766e"}` 等图标值，传 `{"icon":""}` 可移除。此接口不会覆盖同时修改的权限、模型或额度。

## 启动授权

每次进入 `/auth/start` 重新确认当前身份，不能直接展示上次工作区。应用后端生成两份独立随机值，建立绑定当前浏览器的短期事务，按 `state` 区分标签页，过期或消费即删除。Node.js 后端示例：

```js
import { randomBytes, createHash } from 'node:crypto'
const issuer = 'https://sub.ambi.vip'
const state = randomBytes(32).toString('base64url')
const verifier = randomBytes(32).toString('base64url')
const request = {
  response_type: 'code',
  client_id: 'deckivo',
  redirect_uri: 'https://deckivo.ambi.vip/auth/callback',
  state,
  scope: 'profile models:read inference:invoke usage:read offline_access',
  code_challenge_method: 'S256',
  code_challenge: createHash('sha256').update(verifier).digest('base64url')
}
// 仅服务端保存 {state, verifier, redirect_uri, issuer, browserSessionId}。
const authorize = `${issuer}/app-oauth/authorize?${new URLSearchParams(request)}`
```

独立访问时顶层 302 到 `authorize`。未登录会经站点登录页完成站点要求的验证，随后恢复原授权请求。内嵌时只把上述 `request` 对象交给应用启动页，并执行：

```js
window.parent.postMessage({type: 'app.oauth.start', request}, 'https://sub.ambi.vip')
```

也支持 `${client_id}.oauth.start`，例如 `deckivo.oauth.start`。不要发送完整授权 URL、用户 ID、Key ID、分组 ID 或 verifier。父页验证来源、当前窗口、应用标识和回调后，使用本站登录态完成 `preview` 和 `decision`；这两个接口不由第三方调用。拒绝时回调带 `error=access_denied&state=...`，不创建 Key。

### 内嵌应用初始化确认

支持初始化通知的应用在 `app.oauth.start` 消息最外层加入 `wait_for_ready: true`，不要修改 `request`。授权成功后，父页面继续隐藏 iframe，最多等待 15 秒。应用完成登录并挂载工作区后向已配置的父来源发送以下消息。`state` 必须来自本次已验证的授权事务，不能从其他标签页的会话中取值。

```js
window.parent.postMessage({ type: 'app.oauth.ready', client_id, state }, issuer)
```

初始化失败时发送同样结构的 `app.oauth.failed`，不携带错误详情或凭据。父页校验当前窗口、应用来源、Client ID 和 state。拒绝授权和未声明支持通知的旧应用沿用回调页加载事件，旧模式无法确认业务页面是否成功初始化。

## 回调与令牌

先校验并原子取走该浏览器对应的 `state` 事务，拒绝缺失、重复、过期或不匹配的参数。拒绝授权时终止流程。成功时在 60 秒内用后端兑换，回调页禁用缓存、设置 `Referrer-Policy: no-referrer`，立即 303 跳转到无查询串页面。反向代理和应用日志不要记录查询串、认证头或兑换请求与响应体。

```js
// 以下代码仅在后端运行，tx 是取出的授权事务，code 来自回调。
const basic = Buffer.from(`${process.env.APP_CLIENT_ID}:${process.env.APP_CLIENT_SECRET}`).toString('base64')
async function oauth(path, params) {
  const res = await fetch(`${issuer}/api/v1/app-oauth/${path}`, {
    method: 'POST', redirect: 'error',
    headers: { Authorization: `Basic ${basic}` },
    body: new URLSearchParams(params)
  })
  const body = await res.json()
  if (!res.ok) throw new Error(body.error || `OAuth HTTP ${res.status}`)
  return body
}
const tokens = await oauth('token', {
  grant_type: 'authorization_code', code,
  redirect_uri: tx.redirect_uri, code_verifier: tx.verifier
})
```

成功直接返回 `{access_token, token_type:"Bearer", expires_in:900, scope, refresh_token?}`，没有站点响应外层。仅 `offline_access` 返回刷新令牌。访问和刷新令牌按用户与设备会话加密存放，浏览器只持应用自己的安全会话 Cookie。兑换响应丢失时重新启动授权，不能重用 code；原绑定会复用。

```js
const next = await oauth('token', {
  grant_type: 'refresh_token', refresh_token: tokens.refresh_token
})
// 单个设备退出，使用最新一对令牌中的任意一个
await oauth('revoke', { token: next.access_token })
```

仅在访问令牌过期时刷新一次。按会话串行刷新并原子替换整对令牌，旧令牌失效，最长 30 天不因刷新延长。撤销当前会话可重复调用；「已授权应用」撤销会结束同一用户对该应用的全部会话。

## 身份、用量和模型

以下请求均由后端向固定可信站点发送 `Authorization: Bearer <access_token>`，不接受通过查询参数传令牌。`me`、`usage` 使用 `{code:0,message:"...",data:{...}}`，只读取 `data`。不要向调用方透传站点的其他资源。

| 权限 | 接口与返回 |
| --- | --- |
| `profile` | `GET /api/v1/app-oauth/me` 的 `issuer, sub, name`。校验 `issuer`、`client_id` 和 `status`，用 `(issuer, sub)` 关联本地用户，不按邮箱或昵称匹配 |
| `email` | `me.email`，未授予则省略 |
| `models:read` | `GET /v1/models` 返回 `{object:"list",data:[{id,protocol,...}]}`，不加查询参数。使用目录中的模型 |
| `inference:invoke` | `me.binding` 含绑定 ID、状态、组和尾号，不返回原始 Key。`me.default_model, gateway_origin, protocol` 指示默认调用方式 |
| `usage:read` | `GET /api/v1/app-oauth/usage?start=2026-12-01T00:00:00Z&end=2027-01-01T00:00:00Z`；可省略时间，区间左闭右开。`requests, app_actual_cost` 仅计本用户本应用，包括历史绑定 |
| `balance:read` | `usage.balance` 是用户钱包余额，不是应用额度；订阅时为 `null`，`subscription` 含 ID、起止时间、日周月限额。只读授权也按配置分组识别订阅，不建 Key。保留金额字符串原精度和 `currency`，不要自行换算 |
| `offline_access` | 允许刷新当前会话 |

`openai_responses` 使用 `POST /v1/responses`，`anthropic_messages` 使用 `POST /v1/messages`。保留原网关的模型、工具、流式事件和错误格式：

```js
const headers = { Authorization: `Bearer ${tokens.access_token}`, 'Content-Type': 'application/json' }
const resource = async path => {
  const res = await fetch(issuer + path, { headers, redirect: 'error' })
  if (!res.ok) throw new Error(`HTTP ${res.status}`)
  return res.json()
}
const { data: me } = await resource('/api/v1/app-oauth/me')
if (me.issuer !== issuer || me.client_id !== process.env.APP_CLIENT_ID || me.status !== 'active') throw new Error('Identity mismatch')
const { data: models } = await resource('/v1/models')
const model = me.default_model
if (!models.some(item => item.id === model)) throw new Error('model_unavailable')
const anthropic = me.protocol === 'anthropic_messages'
const response = await fetch(issuer + (anthropic ? '/v1/messages' : '/v1/responses'), {
  method: 'POST', redirect: 'error',
  headers: anthropic ? { ...headers, 'anthropic-version': '2023-06-01' } : headers,
  body: JSON.stringify(anthropic
    ? { model, stream: true, max_tokens: 256, messages: [{ role: 'user', content: 'Hello' }] }
    : { model, stream: true, input: 'Hello' })
})
// 检查 response.ok 后按协议消费 response.body，不要在部分输出后自动重放。
```

内嵌会话应和独立会话隔离。应用监听父窗口发来的 `{type:"app.oauth.logout", client_id}`，验证 `event.source === window.parent`、来源白名单及客户端 ID 后，结束对应应用会话和 WebSocket。页面卸载可能丢消息，因此也必须在每次启动时清理旧身份，服务端按用户隔离文件、任务、缓存和历史。不要把浏览器提供的 `user_id` 当身份。

## 故障处理与验收

| 返回 | 处理 |
| --- | --- |
| `invalid_client` | 核对站点、Basic 凭据和轮换状态 |
| `invalid_grant` / `invalid_request` / `invalid_scope` | 检查时效、回调、PKCE、必需权限，重新启动事务 |
| 401 `invalid_token` | 仅已知到期时刷新，否则清除当前会话并重新授权 |
| 403 `insufficient_scope` / `app_disabled` | 补授权或联系管理员；停用时不重试 |
| `group_unavailable` / `model_unavailable` | 检查分组资格、订阅、模型目录及白名单，不自动换组 |
| 409 `binding_disabled` / `key_limit_reached` | 由用户明确重新授权或管理员处理 Key、数量限制 |
| 429 | 按服务端限流提示退避；余额和额度错误沿用网关处理 |

本地测试使用临时 PostgreSQL 中的 `app-fixture` 分组、`test` 模型和 `first`、`second` 两个测试客户端，回调 `https://app.example/callback`。它们只有测试期间有效，不连接付费上游。测试 DSN 使用 lib/pq 键值格式，角色须能新建和删除独立测试数据库：

```sh
cd backend
APP_OAUTH_TEST_POSTGRES='host=/path/to/test/socket user=test dbname=postgres sslmode=disable' \
  go test -race ./internal/server/routes -run 'Test(AppOAuth|MCPOAuth)' -count=1
```

上线前由站点管理员提供真实测试客户端、允许回调、测试分组与可用模型。用两个浏览器账号核对注册验证、拒绝、重复进入、刷新、退出一台设备、切换账号、撤销和个人 Key 不受影响。获准后各做一次小额流式调用，对照站点账单和应用消费；确认嵌入 Cookie 被阻止时仍能独立打开。

## 浏览器直连模型（按应用显式开启）

完成 `439_oauth_app_browser_token.sql` 迁移后，在授权服务和网关实例设置相同的 `SUB2API_BROWSER_CLIENT_ID` 与 `SUB2API_BROWSER_ORIGIN`。来源必须是注册启动地址的 HTTPS 来源，不含路径或末尾斜杠。未配置时不签发浏览器令牌。

应用后端在授权码兑换和刷新请求中增加 `browser_origin`，需要已授权 `models:read`、`inference:invoke`。响应额外返回随机的 `browser_token`，与本次访问令牌同寿命，刷新时同步轮换，撤销同步生效。服务端仅保留摘要。应用只能将这枚受限令牌通过已验证的浏览器会话交给当前页面，禁止下发 `access_token`、`refresh_token` 和客户端密钥。

页面在内存使用 `Authorization: Bearer` 直连 `/v1/models`、`/v1/responses`、`/v1/messages`、`/v1/chat/completions`、`/v1/images/generations`、`/v1/images/edits`、`/v1/videos` 和 `/v1/videos/generations`，视频状态与下载使用 `/v1/videos/{id}` 和 `/v1/videos/{id}/content`。沿用应用分组、模型权限和 Key 的计费规则，不携带跨站 Cookie。浏览器令牌不能访问个人资料、余额或刷新接口。Origin 仅用于浏览器来源约束，令牌本身仍属于敏感凭据。不要记录或持久化它。余额与用量仍由应用后端按授权读取。其他应用继续使用原有服务端协议。

## 普通渠道快捷接入

升级到 `441_oauth_channel_key.sql` 后，在应用中开启自动建 Key，指定分组、默认模型，留空应用模型列表。申请 `channel:read`，关闭 `models:read` 和 `inference:invoke`，OAuth 令牌不能用于网关调用，首次领取长期凭据必须确认。配置网关 `cors.allowed_origins` 包含可信页面的 HTTPS 来源。

应用后端以访问令牌调用 `GET /api/v1/app-oauth/channel`，从 `data` 读取 `client_id`、`name`、`base_url`、`group_id`、`default_model` 和 `api_key`。核对应用、来源和分组，仅通过绑定当前账号的同源会话返回给用户，禁止缓存响应或记录密钥。普通渠道会在浏览器保存密钥，使用可信脚本和服务地址。

同一用户在同一应用的有效授权复用 Key。模型请求携带普通 Bearer Key，沿用网关分组策略和计费。退出单次登录不会停用 Key，撤销应用授权会停用对应 Key，重新授权将创建新 Key。
