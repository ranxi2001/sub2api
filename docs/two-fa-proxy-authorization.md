# 2FA 授权必须使用代理

凭证运营的本地密码/TOTP Worker 必须拿到账号代理、指定管理代理或托管 Mihomo 返回的有效代理 URL。未配置、失效或返回空地址时，后端在解密和下发密码/TOTP 前将任务标记失败；Python Worker 同时校验旧服务端或畸形 claim，在创建临时文件及启动登录进程前拒绝空地址和不支持的协议。保留显式代理的失败行为，禁止改为服务器直连。Codex、Excel、SIWC 的本地密码登录共用此校验。

用户确认两条线为本地 Worker 与远程 Session Studio。本次不改邮箱链接登录，不自动切换账号的重登引擎或代理。首次 2FA 导入的远程登录服务与后续 Session Studio 当前没有可确认的强制代理接口协议；后端在解密/下发凭据前拒绝远程任务，Python 对旧服务端的远程 claim 也在发凭据前拒绝。首次 2FA 的公共入口同样拒绝远程登录。原远程解析、任务生命周期及回归保留在内部协议层，不以删除整个功能代替保护。

这意味着当前远程引擎暂不可用于授权；可导入已有 OAuth 凭据，配置有效代理后使用本地 Worker。给调用远端服务的 HTTP 连接加代理不能保证服务向 OpenAI 的出口，未采用未经证实的 proxy 字段。错误码分别为 `remote_2fa_proxy_unsupported` 与 `password_totp_proxy_required`，不包含账号或代理凭据。

公开协议证据：2026-12-06，Session Studio 根页面引用的 `assets/index-zE79gRGo.js` 构造 `/api/v1/relogin` 请求，字段包括 action/email/auth_mode/password/mfa_secret/mfa_code/inbox_url/account_id/phone_binding_mode，没有代理字段。本站 Session Studio Worker 明确拒绝 `proxy_url`。这些证据仅证明当前公开前端和本站集成不支持指定代理，不能据此推断未公开 API 能力。

固定 toSub2 来源为 `8548397e89bf80e508eda64a87e0d556d43abc84`。`src/protocol-login.mjs` 使用 `--proxy` 参数；`src/tls-transport.mjs:prepareProxy` 在代理为空时配置直连，非空时配置该代理，检测失败抛错。本补丁在进入该执行链前拒绝空代理。

需同时升级应用与登录 Worker，才能保护旧服务端 claim 或旧 Worker 的兼容组合；仅改前端不构成出网约束。上线前应排空/停止旧 Worker 已领取的任务，因为已下发凭据无法通过新后端撤回。本任务未部署、未改变账号或真实执行授权。

回归覆盖：Go claim 的缺代理、空/非法 Mihomo、有效账号/管理/Mihomo 代理和 lease 释放；Python Codex/Excel/SIWC 的空/非法代理拒绝及显式 --proxy 参数。均为虚构凭据和 mock。本地仅内容检查、gofmt 与 git diff --check；测试待 CI。

`reauthProxyURL` 显式检查 active 与到期时间，仅取 `Proxy.URL()`；它不调用通用 fallback 解析器，`fallback_mode=direct` 或 `backup_proxy_id` 不会下发到 Worker，也不会在主代理失败时使用。回归分别覆盖三种 fallback 元数据下的 active/inactive/expired。请求代理组维护路径也只返回有效成员 URL，空组报错。Mihomo 使用 `AcquireBPSTransientLease`，每个节点独立端口，删除节点端口变成 REJECT；订阅导入排除 direct/reject 节点。未修改这些既有禁止直连的实现。
