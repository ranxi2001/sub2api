# Issue #1516 实现摘要

## 改动清单

- 在 `usage_logs` 增加 nullable `discount_original_rate`，只在实际应用用量优惠时写入扣费前倍率。没有优惠的记录保持 NULL，`customer_cost_details` 未改动。
- OpenAI 专用与通用 gateway 计费路径均记录优惠前倍率。扩展单条、批量、best-effort 写入以及读取映射，用户用量 DTO 仅对优惠记录返回新字段。
- `UsageTable.vue` 对有快照倍率的记录显示实际倍率、原倍率和节省金额。节省金额沿用 `total_cost × (原倍率 - 实际倍率)`。无优惠和历史记录不显示。
- API 密钥列表对认证用户本人每个绑定组读取当前有效 grant，返回倍率与失效时间。查询条件固定绑定本人 user ID、密钥 group ID，并过滤未生效和已过期 grant。
- 增加中英文文案和服务、仓储、DTO、费用明细测试。

## 迁移

- 使用迁移编号 **464**，文件 `backend/migrations/464_usage_log_discount_snapshot.sql`。
- 未使用 463。历史记录不回填。

## 验收场景自测

1. 有效优惠的普通 token 请求显示优惠标记、实际/原倍率及节省金额。计费优惠单测验证实际倍率与原倍率快照。前端组件测试已添加对应断言。
2. 未应用优惠（倍率不低于当前倍率、成本高于优惠倍率或自定义价格卡）不生成原倍率快照。费用组件仅在 `discount_original_rate` 非空时显示标记。
3. API 密钥页读取仍有效的 grant 并显示倍率和失效时间。仓储 SQL 用 `starts_at <= now()` 与 `ends_at > now()` 过滤，空结果不展示。
4. 本人数据范围通过服务从认证 subject 的 user ID 调用密钥列表，并在 grant 查询中同时限定 user ID 与 group ID。服务和 SQL mock 测试覆盖该参数绑定。
5. 历史行新列为 NULL，DTO 使用 `omitempty` 不返回字段。新增 DTO 测试确认历史 JSON 不含该字段。

## 实跑测试

- `go test -tags unit ./internal/service -run '^TestUsageDiscountOrdinaryTokenOnly$|^TestAPIKeyServiceListAddsOnlyOwnerDiscount$' -count=1`：通过。
- `go test -tags unit ./internal/repository -run '^TestUsageLogStaticInsertShape_PlaceholdersMatchArgTypes$|^TestPrepareUsageLogInsert_UpstreamRequestIDArgWiring$|^TestActiveUsageDiscount' -count=1`：通过。
- `go test ./internal/handler/dto -run '^TestUsageLogFromService_ExposesDiscountSnapshotOnlyWhenPresent$' -count=1`：通过。
- `git diff --check`：通过。
- 前端 Vitest 未运行。仓库没有安装 `frontend/node_modules`，pnpm 以 `ERR_PNPM_VERIFY_DEPS_BEFORE_RUN` 拒绝运行，提示 lockfile 与 package overrides 配置不同步。没有改动依赖锁文件。
- 全量 Go service 测试未完成。整包运行时有其他测试持续输出环境变量调试日志，已停止该长测，改为以上定向测试。

## 提交

- 本地提交，作者 `ranxi2001 <ranxi169@163.com>`。
- 未 push。
