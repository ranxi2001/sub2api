# 管理 API 路由权限覆盖合同

`testdata/admin-route-policy.tsv` 是管理面路由的显式审查清单；`TestAdminRoutePolicyCoverage` 通过真实 Gin 注册树检查它。它只校验已有授权，不是第二套运行时权限引擎，不改变 `adminaccess`、observer、全权兼容 Key 或 step-up 的默认行为。

来源：定向移植 [kiss-kedaya/sub2api@7d4d77cc29daa98b674eeefa65505d9282a1c34b](https://github.com/kiss-kedaya/sub2api/commit/7d4d77cc29daa98b674eeefa65505d9282a1c34b) 的 `Route`/`UnclassifiedAdminRoutes`、完整注册树枚举及未分类路由负例。原提交还包含机器 Key 默认拒绝、存储迁移、审计和前端，未引入这些部分。来源的目录前缀分类改成精确 method + Gin path；本 fork 的全权兼容自动化仍按已有合同工作。

## 清单字段

每行八列，以 Tab 分隔，按路径、方法排序。动态参数必须使用 Gin 注册名（例如 `:id`），不能用真实 ID 或目录通配规则代替。

| 字段 | 含义 |
| --- | --- |
| method / gin_path | 实际注册的方法和完整路径。增加、删除、更名、改方法都必须人工审查对应行。 |
| class | `read` / `write` 是普通接口用途分类，不保证响应无敏感信息；`secret` 标记凭据、2FA、导出/备份或插件操作；`dangerous` 标记权限提升、删除或进程生命周期操作；`user` / `public` / `worker` / `capability` 是明确例外。类别不是授予权限的依据。 |
| auth | `admin` 必须实际挂管理认证；`user` 必须挂用户 JWT；`handler` 是明确由 handler 处理的 worker、能力 URL、支付通知/公开查询等例外，不能用它兜底未知管理路由。 |
| step_up | `route` 必须实际挂 step-up 中间件，且离线请求确认到达该门控；`handler` 表示用户角色提升/observer 范围扩张或关闭 step-up 设置时的条件校验；`none` 仅记录没有上述 step-up，不代表无其他授权。 |
| observer_admission | 现有 `ObserverAccountRouteAllowed` 的动作准入；账号范围仍由 handler 检查。 |
| full_key_admission | 现有 `adminaccess.RouteAllowed(FullAccess)` 的动作准入，**不代表最终请求必定放行**：step-up、生命周期 JWT 边界、handler 与合规校验继续生效。旧全权 Key 不被本清单收窄或扩大。 |
| restricted_permissions | 可独立准入该动作的现有权限 ID，逗号分隔排序；`-` 表示无受限权限。逐个权限检查，不能把不同规则的范围合并。 |

## 范围与已有安全边界

枚举 `RegisterAdminRoutes`、`RegisterPaymentRoutes` 和 `RegisterPageRoutes`，包括所有可选 handler。覆盖 `/api/v1/pages` 这个没有 admin 前缀的管理员入口，同时明确列出同注册器中的用户、支付 webhook、公开订单查询、worker 和静态资产例外。`server/TestAdminRoutePolicyFullRouterParity` 另外直接调用应用的 `registerRoutes`，核对完整路由树中的所有 admin 前缀/管理认证入口与清单相等；今后新增其他 registrar 也不能绕过这道检查。只枚举路由、检查中间件链；不会执行业务 handler、连接数据库或发上游请求。

账号/代理导出、会话导出与下载、备份下载、管理 Key 变更已有路由级 step-up，敏感合同测试单独锁定。`step_up_enabled` 默认关闭；开启时机器凭据不能通过 step-up。全权 Key 仍无法管理管理 Key 本身。普通只读管理页不会因本项新增 2FA 提示。

账号 TOTP 轮换/恢复/导出是独立业务能力，清单标为 `secret`，不会冒充已经挂 step-up：现状是管理认证、observer 拒绝及 `rotationPrivate` 防缓存，worker 使用独立 token。进程 restart/update/rollback 标为 `dangerous`，按已有管理认证执行；本项没有重定这些历史策略。条件 step-up 的行为回归位于 `user_handler_role_stepup_test.go` 和 `setting_handler_stepup_switch_test.go`，真实 factor/grant、开关关闭及机器凭据拒绝回归位于 `middleware/step_up_test.go`。

MCP 私有路由树使用 `managementmcp.DispatchAuth(true)`，不复用 admin API Key 准入。`TestAdminRoutePolicyMCPTools` 核对每个 admin tool 的目标都已分类；已有 `TestMCPToolCatalogTargetsRegisteredManagementRoutes` 核对真实注册与传输未认证拒绝，`TestMCPDispatchAuthCannotBeForgedOrUsedForAnotherRoute` 等覆盖 dispatch 身份、scope、只读限制、精确 method/path 绑定。工具目录不等于公开所有管理路由，step-up 对 MCP 仍按机器凭据拒绝。

## 修改与验收

1. 阅读新增路由的 handler 与已有鉴权合同，确定动作、凭据暴露/副作用、observer、受限 Key 和兼容 Key 行为。
2. 人工添加或修改精确行，不从运行结果盲目批准。清单没有自动更新模式。新增权限时同时审阅 `adminaccess/catalog.go`，本文件不能授予权限。
3. 路由级 step-up 需要在真实注册处挂中间件；需要按请求内容门控时补 handler 的分支测试。不要仅把 TSV 改成 `none` 来通过测试。
4. 运行既有主后端单元测试。定向命令（目录 `backend`）：

```sh
GOMAXPROCS=2 GOFLAGS=-p=1 go test -tags=unit ./internal/server ./internal/server/routes -run 'TestAdminRoutePolicy|TestScopedAdminRegistered|TestAdminFullAccessRegistered' -count=1
GOMAXPROCS=2 GOFLAGS=-p=1 go test -tags=unit ./internal/server/middleware -run 'TestEnforceStepUp|TestObserverAdminAuth|TestObserverRoutes' -count=1
```

未知路径、已有目录下的新子路由、新方法和新增公开路径会使覆盖检查失败。授权行为用真实管理认证的 admin JWT、observer、受限/全权 Key、匿名请求回归；资源范围与响应裁剪继续由现有 `custom_admin_key_*` 回归验证。无生产数据或 UI 变更，不新增专属 workflow。
