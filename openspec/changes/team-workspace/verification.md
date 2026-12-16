# 团队工作台交付说明

最初以 Sub2API v2.29.5（`7a6600958`）为基线，提交前基于 `production`（`938ce4969`）复审。本次范围对应原方案 A、B 两期，并补上调用明细和钱包流水 CSV。未连接生产数据库或发布版本。进度见 [实施计划](tasks.md)。

## 页面走查

| 角色 | 建议走查路径 | 正常结果 |
| --- | --- | --- |
| 拥有者 | 概览 → 费用排行 → 成员 → 用量 | 能看到当前成员、密钥、分组、模型和 UTC 日期范围。导出沿用上次已执行的查询，尚未提交的编辑不参与导出 |
| 拥有者 | 成员与邀请 → 新建邀请 → 定向邀请 | 可以设定额度、周期和分组。管理员身份只通过定向邀请授予。发送邮件需要主动勾选，复制链接始终可用 |
| 管理员 | 成员与邀请 → 普通成员 → 修改额度 | 只提交改动字段。不能编辑自己或其他管理员，也没有转出、移交和解散入口 |
| 普通成员 | 登录或注册 → 验证邮箱 → 接受邀请 → 团队概览 | 查看剩余额度、重置时间、可用分组和本人调用明细。没有团队钱包或操作记录入口 |
| 普通成员 | 自建关闭 → 申请密钥 → 管理者审核 → 本人领取 → 配置客户端 | 申请按当前成员关系生效。明文仅保留到本次回执或配置窗口关闭。之后可打开带占位符的模板 |
| 拥有者 | 钱包与账单 → 转出 → 设置 → 移交或解散 | 核对余额、冻结、出资上限和待结算状态。移交需要主动选择接收人。平台禁用不能由团队自行解除 |
| 多团队用户 | 个人密钥或用量 → 选择团队 → 切换团队 | 保留对应标签，旧页面的迟到响应被忽略。离开团队前会询问是否放弃未保存的设置 |

## 服务端与数据

- 详情、成员和密钥列表返回 `allowed_actions`，前端结合角色和资源状态显示操作。服务端仍执行实际写入校验。密钥列表带可编辑配置，省去额外的逐行读取。密钥响应中的持有人只含 ID 和用户名。
- `/api/v1/teams/:id/usage` 返回调用记录、分页和同一筛选范围的总计。查询日期按 UTC 自然日计算，默认近 30 天，最多 366 天。成员仅查看本人，已删除的密钥保留历史归属。`/usage/summary` 保留原结算口径，含没有逐次调用日志的批量结算，两个口径可能存在差额。
- 调用明细与 `/wallet/ledger` 支持 `format=csv`。服务端逐行输出，钱包全量下载仅对管理者开放，不选择个人余额和邮箱。导出对电子表格公式前缀做文本转义。下载超时或连接中断时应重新导出并核对记录数。
- `/requests` 支持申请与查询，`/requests/:request_id/decision` 负责审核或取消，`/requests/:request_id/claim` 由申请人验证后领取。授权消费与密钥落库处于同一事务。成员身份、角色或相关策略变化会使失效申请自动取消。申请有效期 7 天，领取时按账号要求验证密码和二次验证码。审核通过后，密钥另有 7 天的领取期限。
- `/wallet/preview` 仅作提示，真正写入时仍由资金事务核对。`/attention` 提供待接受邀请数和最多 5 名额度接近上限的成员。`/activity` 保存受限字段的变动记录，不写密码、完整令牌或申请正文。预算提醒在工作台展示，不主动发送站外通知。

## 迁移与交付边界

| 迁移 | 内容 | 兼容性 |
| --- | --- | --- |
| `424_team_owner_pause.sql` | 记录拥有者主动暂停 | 已有禁用团队默认保留平台限制 |
| `425_team_member_policy.sql` | 额度周期、分组限制、邀请接受记录和月度计算函数 | 已有成员保留累计方式。月度额度于每月 1 日 00:00 UTC 进入新周期。旧邀请仅可回填原表保留的接受人 |
| `426_team_invitation_delivery.sql` | 邮件投递状态和限频索引 | 默认不发信。同一邀请人每小时限 20 次，对同一收件人间隔至少 5 分钟 |
| `427_team_access_requests.sql` | 当前成员关系的申请、审核与领取状态、自动失效触发器 | 不替旧成员自动创建申请或密钥 |
| `428_team_activity.sql` | 操作记录和团队内倒序索引 | 从新版本开始记录，不补造过去的操作 |

邮件复用进程内队列。主站依赖配置好的 HTTPS 前端地址和邮件服务，子站依赖可用且已验证的域名。`submitted` 只表示邮件服务已受理。进程重启后仍处于排队状态的任务超过 5 分钟显示未确认，不自动重发。邀请链接仍可手动分享。持久化的投递回执、真实邮箱送达和外部模型计费都未在本地验证。

## 发布与回退建议

1. 先在隔离环境备份并验证可恢复性，确认目标分支的迁移编号没有冲突，再按序应用 424–428。在切换流量前同时核对应用版本、网关及批处理进程。旧进程不了解月度额度和分组限制。
2. 沿用现有团队功能开关。建议先在测试环境用三种角色走完上表。尚未提供按指定团队分批放量的独立开关。
3. 前端异常时可切回旧静态资源，保留新后端和迁移。旧页面看不到新申请与周期配置，应暂缓新邀请并继续执行现有策略。
4. 如需回退后端，先停止相关写入、排空进行中的请求并核对冻结、余额、有效策略和已批准未领取的申请。优先修复后滚动升级。直接切到旧版本可能遗漏新限制。保留账本和审计记录，不重放转账，也不在带有新业务数据的库上直接删除新增表或列。

## 本地验证记录

2026-12-16（北京时间）在 Windows 本地完成以下首轮定向回归。测试数据全部来自隔离环境或模拟接口。后续复测覆盖部分相同用例，各轮计数不相加。

| 范围 | 实测结果 | 重点 |
| --- | --- | --- |
| Go 单元测试 | 19 项顶层测试通过 | 角色动作、授权、邮件回退、密码验证失败保留登录态、CSV 和敏感字段过滤 |
| PostgreSQL 集成 | 8 项通过 | 新增 5 项团队流程和 3 项现有计费回归。覆盖并发领取、成员范围与分页、月界、冻结与待结算、禁用来源和资金守恒 |
| 前端 Vitest | 17 个测试文件，232 项通过 | 团队面板、额度、预算、弹窗、登录、注册、邮箱验证、个人密钥与用量入口、中英文键完整性 |
| 静态检查与构建 | 通过 | 34 个 Go 文件格式检查、38 个 TS 或 Vue 文件 ESLint、国际化检查、Vue 类型检查、Vite 构建、Go 嵌入前端构建、`git diff --check` |
| 浏览器 | 15 条流程通过，另检查 38 个页面布局 | 覆盖 320、360、390 和 1360 像素宽度，检查中英文与深浅主题，未见页面整体横向溢出 |

浏览器使用本地生产构建和 Chromium，模拟全部 API，拦截外部访问。检查了成员和权限修改、密钥配置保留、导出与转出校验、管理员审批、成员领取与明文清除、成员提额、设置未保存提醒、注册验证回跳、登录回跳、团队切换时旧响应晚到、失败重试和禁用、密码错误、个人密钥入口、个人用量入口和键盘焦点。后端分别运行单元与数据库集成测试。尚需在预发布环境验证浏览器与完整后端联调、真实邮件服务及高并发负载。

### 用户侧栏精简后的补测

移除用户侧栏搜索框下的余额、今日已用与充值、用量快捷按钮。用户菜单的昨日排名继续复用顶栏、仪表盘和账单共享的消费数据。顶栏个人余额、团队概览余额及原导航入口保留。

本轮复跑 13 个测试文件的 97 项用例，ESLint、类型检查、前端和 Go 嵌入构建通过。浏览器使用模拟接口，检查了 1360、390、360 和 320 像素宽度下的团队导航，以及个人仪表盘、使用记录、账单之间的跳转。模拟兑换后顶栏和账单余额同步，关闭支付后不显示充值入口，仪表盘消费摘要出错后可重试。本轮用例和前表部分重叠。

### 对齐 production 后的复审

- 将迁移编号顺延至 424–428，保留上游 422、423 的迁移内容和校验和。新请求锁定团队后再次检查成员及密钥的分组权限。普通请求、批量图片和视频预扣按数据库定点金额共同判断额度。已有冻结仍可结算或退还。
- 调用明细和 CSV 在同一只读快照中检查当前成员权限并查询数据。离队后旧筛选条件失效。登录与注册回跳只携带邀请路径，舍弃来源参数和片段。
- 站点管理员可见五类新功能提示。同一功能在不同入口共享关闭状态，按当前浏览器和管理员账号保存。普通团队用户不显示这些提示。
- 22 项 Go 顶层单测及 29 个文件的 408 项前端用例通过。47 个前端源文件 ESLint、34 个 Go 文件格式检查、Wire 生成、类型检查、前端生产构建和 Go 嵌入构建通过。
- 16 项 PostgreSQL 集成测试通过，包括 8 项团队工作台、3 项原有团队结算及 5 项视频预扣回归。升级测试在迁移 423 后写入历史数据，再执行两次完整迁移和校验，确认平台禁用、钱包余额及冻结、原额度和已接受邀请均保留。
- 复跑 15 条浏览器流程和 4 种宽度的侧栏布局，补测带来源参数的邀请登录与注册，以及站点管理员关闭提示后刷新。浏览器使用真实前端构建和模拟 API。
- 最终前端全量 Vitest 的 706 个文件通过，7,427 项通过、53 项跳过。全仓 ESLint 为 0 错误、1 条既有警告。后端使用 golangci-lint 2.14.0 检查相对基线的改动，未发现遗留问题。
- `.github/scripts/customer-flow-evidence.mjs` 在 Windows 上以浏览器 URL 格式查找构建文件，使用软件渲染核对图表。1440 像素中文浅色、390 像素中文深色和 1440 像素英文深色三组个人导航、接入、账单和用量流程通过，检查 21 张截图，无页面错误、未匹配接口或外部请求。

### 复跑主要检查

从 worktree 根目录运行以下 PowerShell 命令。前端使用 pnpm 9.15.9。数据库测试使用隔离 PostgreSQL 19 和 miniredis，复跑前仅在测试进程中设置 `CI=true`、`SUB2API_TEST_POSTGRES_DSN` 和 `SUB2API_TEST_REDIS_URL`，使用可重建的专用测试实例。禁止指向生产库。浏览器走查可按上方角色表复核，临时截图脚本未随仓库提交。

```powershell
Push-Location frontend
pnpm.cmd install --frozen-lockfile --ignore-scripts
pnpm.cmd exec vitest run src/components/layout/__tests__ src/components/common/__tests__/NewFeatureBadge.spec.ts src/stores/__tests__/newFeatureNotices.spec.ts src/composables/__tests__/useCustomerSummary.spec.ts src/components/teams src/i18n/__tests__/localeKeyCompleteness.spec.ts src/views/user/__tests__/BillingView.spec.ts src/utils/__tests__/teamPolicy.spec.ts src/utils/__tests__/teamBudget.spec.ts src/utils/__tests__/teamWorkspace.spec.ts src/components/common/__tests__/BaseDialog src/components/keys/__tests__/UseKeyModal.spec.ts src/views/auth/__tests__/RegisterView.spec.ts src/views/auth/__tests__/LoginView.spec.ts src/views/auth/__tests__/EmailVerifyView.spec.ts src/views/user/__tests__/KeysView.spec.ts src/views/user/__tests__/UsageView.spec.ts --maxWorkers=2 --minWorkers=1
$files = git diff --name-only --relative --diff-filter=ACMRT origin/production...HEAD -- 'src/*.ts' 'src/*.vue'
if ($files) { pnpm.cmd exec eslint $files }
pnpm.cmd run lint:check
pnpm.cmd exec vitest run --pool=threads --maxWorkers=5 --minWorkers=1
pnpm.cmd run build
Pop-Location

Push-Location backend
$goFiles = git diff --name-only --relative --diff-filter=ACMRT origin/production...HEAD -- '*.go'
if ($goFiles) { gofmt -l $goFiles }
go generate ./cmd/server
golangci-lint run --timeout=30m --concurrency=2 --max-issues-per-linter=0 --max-same-issues=0 --new-from-rev=origin/production ./...
go test -tags unit -p 2 ./internal/service ./internal/handler ./internal/repository ./internal/server/routes ./internal/handler/dto -run '^(TestTeam|TestCompanyTeam|TestBatchImageTeam|TestAPIKey.*Team|TestVideoPrecharge|TestEmailQueue)' -count=1 -v
go test -tags integration -p 2 ./internal/repository -run '^(TestTeamWorkspace|TestCompanyTeam|TestVideoPrecharge|TestVideoAbandoned|TestVideoPlatformQuota|TestVideoConcurrent)' -count=1 -v
go build -p 3 -tags embed -o "$env:TEMP\kiana-team-server.exe" ./cmd/server
Pop-Location
git diff --check origin/production...HEAD
```

文件筛选以本地 `origin/production` 与当前分支的共同祖先为基准。前端构建提示浏览器兼容数据较旧、Node DEP0190 弃用及部分包超过 500 kB，均未阻断构建。团队工作台页面分包约 137 kB，gzip 后约 34 kB。
