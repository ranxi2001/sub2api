# 自动配置强制代理时的 2FA 授权

只有 OAuth 自动配置 `enabled=true`、`platform=openai`、`auto_proxy_enabled=true` 三者同时满足，才给后续密码/TOTP 授权启用本次强制代理约束。未开启、平台不匹配时，本地 Worker 和 Session Studio 保留原行为。读取自动配置失败时拒绝领取任务，不把失败伪装成开启或关闭。

已通过首次自动配置获得 `oauth_initial_proxy_required` 永久标记的账号，继续保留原有绑定保护：即使后来关闭模板，也必须使用该账号有效、未过期、无回退的静态代理，不能借重登改用 Mihomo 或其他 override 绕过。

后端自行计算 `proxy_required`，只经已认证 Worker claim 下发，普通客户端的输入不能覆盖。该标记为 true 时，本地 Worker 在解密/下发前及 Python 子进程启动前校验代理，覆盖 Codex、Excel、SIWC；Session Studio 无可验证强制出口契约，因此在解密/发送密码前拒绝。false 或旧 claim 缺字段沿用原 Worker 行为。首次远程 2FA 继续复用 #1189 已有的自动配置开关判断。

当前 Session Studio 集成未发送 proxy 字段，公开页面引用的 `assets/index-zE79gRGo.js` 构造 `/api/v1/relogin` 同样没有该字段。证据限于现有公开前端/集成，不能推断未公开 API 能力。仅给调用远端服务的 HTTP 请求加代理不能决定该服务到 OpenAI 的授权出口。原远程解析、任务生命周期及回归完整保留。

`reauthProxyURL` 检查 active/expiry，仅传 `Proxy.URL()`，不会转发 fallback_mode 或 backup_proxy_id；主代理失效不改为 direct/backup。请求代理组只选有效成员，空池报错。Mihomo 每节点使用独立端口，删除节点指向 REJECT；订阅导入排除 direct/reject。固定 toSub2 `8548397e89bf80e508eda64a87e0d556d43abc84` 在显式代理失败时抛错，空配置才采用 direct；强制模式会提前拒绝空配置。

需要同时升级应用与 Worker。旧 claim 没有新字段，因此升级前应排空旧 Worker 已领取任务；关闭模板不会解除已标记账号的永久保护。无数据库迁移、不自动切引擎/账号配置，不改计费。本任务只做代码与公开资料检查，没有生产操作或真实授权验证。

回归包含自动配置开启/关闭、平台不匹配、旧/false claim、本地有效/缺失代理、永久保护与配置读取失败，原协议回归保留。本地没有运行测试或构建，交给当前 PR CI；仅执行 gofmt 与 git diff --check。
