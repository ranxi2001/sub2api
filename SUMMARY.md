# 供应商门户第二轮移植记录

分支 `feat/supplier-phase2-port`，production 基线 `d4463b97e`（v2.33.0）。本地身份 `ranxi2001 <ranxi169@163.com>`，未推送。

## 移植范围和冲突

按 `PHASE2.patch` 的路径逐项对照 `SUMMARY2.md`，排除已存在的输入说明，预期 28 个修改文件和 5 个新增文件。实际命中 31/33 个路径，25 个修改、6 个新增。五个预期新增文件均在，`frontend/src/api/supplierAccounts.ts` 在 production 不存在，按补丁新增单笔和批量接受方法。没有额外业务文件。

**两个文件未能按原路径移植。** 本地无一期提交 `e45f3b6b9`，origin 未列出 `feat/supplier-account-form-reuse`，短提交号也无法取回。按 brief 在以下依赖处停止，需要一期完整源码或包含一期的补丁才能对齐。

- `backend/internal/handler/supplier_management.go` 缺失。补丁只给出 EditFull、Detail、Accounts 的局部差异，production 没有前两个接口及相应路由。未猜写凭据读写、脱敏及完整编辑逻辑。列表报价、接受状态和小时/今日用量合入现有 `supplier_handler.go` 的 Accounts，保留现有导入和更新入口。
- `frontend/src/views/admin/AccountsView.vue` 缺少一期供应商模式、表单及接口适配。保持管理端原样，未将管理端数据请求接入门户。将状态、来源、接受、调度限制、用量、统计弹窗和按名称筛选接入 `SupplierView.vue` 现有账号卡片。未实现一期共享表格和完整表单复用。

其余冲突的处理如下。

- `supplier_handler.go` 的 Overview 原用全平台汇总。按本人范围统计并发、分钟和小时用量。`supplier_handler_test.go` 保留 production 导入、删除与隔离测试，替换旧的核价即批准预期，加入接受、未接受禁调度和报价隔离测试。缺失一期接口对应的测试无法应用。
- `SupplierView.vue` 和 `SupplierView.spec.ts` 保留退出、批量导入、确认删除，叠加三模块与按展示版本接受的测试，并用实际账号卡片验证状态和调度限制。
- `newFeatureNotices.ts` 保留已有通知并增加目录标识，`en/supplier.ts` 和 `zh/supplier.ts` 逐项合并文案。补丁自带的 `SUMMARY2.md` 未覆盖输入。

## 迁移与路由

`463_supplier_rate_acceptance_catalog.sql` 与补丁 SQL 逐字节一致。迁移测试及 PG 测试均已引用 463。保留账号定制 > 供应商定制 > 标准公示 > 待定价、版本锁、变价停调度解绑及存量全量停调度待重接受。production 另有 `463_upstream_key_auth.sql`，保留两者。`migrations_runner.go` 按完整文件名排序并按文件名查询校验和。

新增管理路由共五条，产品列表、创建、修改、删除和账号指定产品均已登记在 `admin-route-policy.tsv`。`git diff --check` 和 `git diff --cached --check` 通过。

## 实跑验证

- 后端在 `backend` 执行 `go test -count=1 -json -vet=off -tags=unit -run 'Supplier|TestAdminRoutePolicyCoverage|TestAPIContracts' ./internal/{handler,service,repository,server/routes,server,server/middleware}`。按顶层测试计，handler 13、service 5、repository 3、server/routes 1、server 1、server/middleware 1，共 24 项全部通过，另有 20 个子测试通过，零跳过。包括管理路由覆盖和 API 契约。
- 工作区内独立 PostgreSQL 18 实跑 `TestSupplierPricingPostgres/CredentialRotationPreservesAcceptance` 通过。账号命中 `plan_type=pro` 后接受并绑定，单独修改 `access_token`，验证版本仍为 1、接受和调度仍开启、分组仍在。随后变价停调度解绑、旧版本冲突及四层定价检查通过。数据库已停止。该回归只验证触发器，production 自助 PUT 换凭据仍会在探测前主动暂停，成功后需显式恢复。
- 前端执行 `vitest run supplier localeScopes --minWorkers=1 --maxWorkers=1`，3 文件 15 项全通过，其中 SuppliersView 6、SupplierView 5、localeScopes 4。
- 未跑全仓测试、完整历史迁移链、前端全量类型检查、浏览器 E2E 和并发压测。PG 使用精简表结构验证本次迁移。
