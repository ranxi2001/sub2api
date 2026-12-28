# 供应商门户第二程移植

在 `feat/supplier-phase2-port` 的第一程 `3767f4720` 上继续，对照 production `d4463b97e`（v2.33.0）和只读 `REF-phase2/`。提交身份为 ranxi2001 <ranxi169@163.com>，仅本地提交。

## 补齐与取舍

- `supplier_management.go` 和 `supplier_handler.go` 分别与 REF 逐字节相同。production 的导入、更新和删除仍在 `supplier_accounts.go`。抽取 `createSupplierAccounts`，供旧导入和完整创建共用事务、默认价锁、停调度、报价回读和 outbox。旧导入仍先探测模型。删除第一程在 `supplier_handler.go` 中临时合入的列表。保留个人汇总、用量和账单。通过 `handler/wire.go` 和 `cmd/server/wire_gen.go` 注入已有性能仓库，按当前页账号读取。
- 下表路径均在 `/api/v1/supplier` 下，经 JWT 和 `Scope` 校验。账号列表不返回 credentials 或 extra。本人详情按 REF 保留编辑所需凭据，递归剔除归属、分组、绑定、结算等受限字段。编辑先锁定本人账号，保留服务端自动绑定配置，提交后重读详情。

| 方法及路径 | 处理函数 | 本次变化 |
|---|---|---|
| GET `/accounts` | Accounts | 原路径切换为分页、筛选、排序、报价、用量、性能和并发列表 |
| POST `/accounts/full` | CreateFull | 新增完整创建 |
| GET `/accounts/:id` | Detail | 新增本人详情 |
| PATCH `/accounts/:id` | EditFull | 新增完整编辑 |
| GET `/account-proxies` | ProxyOptions | 新增可用代理选项 |
| POST `/accounts/:id/test` | TestConnection | 新增本人连接测试 |

- `supplierAccounts.ts` 与 REF 逐字节相同。`AccountsView.vue` 在 production 与第一程中相同，本程接入 REF 供应商模式，同时保留 production 将普通和强制用量刷新分批的实现。另隔离筛选偏好，编辑完成后重新拉取列表，避免把含凭据的详情合进表格。`SupplierView.vue` 保留 production 退出入口，其余按 REF 恢复看板、账号、用户三模块。移除第一程账号卡片和手写导入表单，保留旧批量导入 API。
- REF 只有五个文件。按其 props 和接口接通现有 `CreateAccountModal`、`EditAccountModal`、`AccountTableFilters`、`AccountTestModal`，复用 `AccountStatsModal`。新增 `SupplierTermsFields` 仅承载申报倍率和三项策略。代理只显示名称和协议，连接测试手填模型 ID。保留 API Key 编辑未变化的名称以满足 PATCH 必填约束。供应商路由加载共享表单和个人资料所需的语言包。

## SUMMARY2.md 文件核对

下表路径分别相对 `backend/`、`frontend/src/`。第一程已落地项沿用，未重复套用补丁。

| 文件 | 对齐结果 |
|---|---|
| `migrations/461_supplier_rate_acceptance_catalog.sql` | 第一程改号为 `463_supplier_rate_acceptance_catalog.sql`，与 `463_upstream_key_auth.sql` 按完整文件名并存，本程未改 SQL |
| `internal/handler/supplier_pricing.go` | 沿用账号定制、供应商定制、标准公示、待定价优先级及版本锁、按 ID 锁行、同事务批量接受 |
| `internal/handler/supplier_accounts.go` | 合并完整创建与旧导入事务，保留 PUT 自助调度闸门、换凭据和 DELETE |
| `internal/handler/supplier_management.go` | 本程补齐全部六个处理函数和字段清理 |
| `internal/handler/supplier_handler.go` | 本程移除重复 Accounts，保留 Scope、看板和报表 |
| `internal/handler/supplier_admin.go`、`supplier_board.go` | 沿用管理端定价和看板状态 |
| `internal/service/supplier_binding.go` | 沿用接受后入组和暂停限制 |
| `internal/server/router.go` | 补齐上述路由，保留公示、本人报价、单个和批量接受 |
| `internal/server/routes/admin.go`、`routes/testdata/admin-route-policy.tsv` | 沿用五条管理路由和写操作二次验证，本程无新增管理路由 |
| `internal/server/middleware/jwt_auth.go` | 沿用供应商域及本人资料、安全功能白名单 |
| `views/supplier/SupplierView.vue`、`views/admin/AccountsView.vue` | 本程恢复三模块、Top 账号按名称跳转、共享表格、表单和按展示版本接受 |
| `views/admin/SupplierSettingsView.vue`、`SupplierBoardView.vue`、`SuppliersView.vue` | 沿用目录、状态和定制价格管理 |
| `views/user/ProfileView.vue` | 沿用嵌入式个人设置 |
| `components/admin/account/AccountStatsModal.vue`、`components/admin/supplier/SupplierRateProducts.vue` | 沿用本人按日和模型统计、产品目录维护 |
| `api/admin/suppliers.ts`、`api/supplierAccounts.ts` | 沿用管理 API，补全供应商 API 和供给策略 |
| `types/index.ts`、`constants/newFeatureNotices.ts` | 补齐 Account 申报倍率、版本和策略类型，保留通知 |
| `i18n/locales/{en,zh}/supplier.ts` | 沿用双语文本，另修改 `i18n/scopes.ts` 加载共享文案 |
| `internal/handler/supplier_handler_test.go`、`supplier_pricing_postgres_test.go` | 新增完整创建、编辑事务、归属隔离，以及 PG 存量账号、列表与详情验证 |
| `internal/service/supplier_test.go`、`internal/repository/supplier_migration_test.go`、`internal/server/middleware/supplier_self_test.go` | 沿用并实跑 |
| `views/admin/__tests__/SuppliersView.spec.ts`、`views/supplier/__tests__/SupplierView.spec.ts` | 保留管理端和门户回归，卡片用例迁移至共享表格、创建、编辑及连接测试弹窗套件 |

## 实跑结果

- Go 使用 `-count=1 -json -vet=off -tags=unit`。`Supplier|TestAdminRoutePolicyCoverage|TestAPIContracts` 覆盖 handler 16、service 5、repository 3、server/routes 1、server 1、server/middleware 1，共 27 个顶层、21 个子测试。`Supplier|TestJWTAuth` 在 handler/admin 和 server/middleware 通过 13 个顶层、15 个子测试。另跑 `TestAdminRoutePolicyFullRouterParity|TestAdminRoutePolicyCoverage` 两项通过，`cmd/server` 编译通过（无匹配测试）。按包和测试名去重合计 **40 个顶层、36 个子测试通过，零跳过**。无公共后端 DTO 或 settings 字段变动，契约金样无需修改。
- 独立 PostgreSQL 18 在本机 55463 端口实跑 `TestSupplierPricingPostgres` 及两个子测试，已计入 Go 结果。向精简 schema 预置已批准、可调度且已入组的账号，执行完整 463 SQL，验证停调度、解绑、四层优先级、未接受禁调度、接受、变价和旧版本 409。`CredentialRotationPreservesAcceptance` 只换 access_token，版本仍为 1，接受、调度和绑定均保留。`AccountManagement` 验证列表归属、用量、快照成本和详情过滤。测试 schema 已删除，独立 PG 已停止。
- `vitest run supplier localeScopes AccountsView AccountStatsModal ProfileView /CreateAccountModal.spec /EditAccountModal.spec /AccountTestModal.spec --minWorkers=1 --maxWorkers=2` 共 **21 文件 651 项通过**。包含真实共享表单和供应商连接请求。部分管理端测试输出缺少路由注入、代理 mock 或 jsdom 请求错误等 stderr，未造成测试失败。
- `vue-tsc --noEmit` 通过。`git diff --check` 和 `git diff --cached --check` 通过。日志在工作区 `.verify/`，未提交。

## 差异和验证边界

- REF 未提供共享子组件源码或供应商专用 OAuth 授权交换路由。供应商创建页仅展示能走完整创建接口且无需管理端授权交换的选项，未开放管理端 OAuth 登录、2FA 导入和 BPS 授权。后端仍按 REF 接受 OAuth 类型，已有账号可通过共享表单编辑。未另写凭据协议。Top 账号仍按名称筛选，同名可能有多条。
- PG 回归验证数据库触发器，未对真实外部上游发起调用。旧 PUT 换凭据的探测前暂停行为仍保留。没有跑全部历史迁移、全仓测试、浏览器 E2E、并发和大表压测。上线前仍需通知存量供应商重新接受报价。
