# 历史 CI 归档

## PR #1334 添加账号平台按钮取证

[pr1334-platform-picker-ui.yml](pr1334-platform-picker-ui.yml) 原样归档已完成的临时取证入口；脚本仍在 `.github/scripts/pr1334-platform-picker-ui.mjs`。候选 `6b33972cb7dcc171059d2af084b62e726d9ee5a9` 在 [run 49296172572 / attempt 2](https://github.com/ranxi2001/sub2api/actions/runs/49296172572/attempts/2) 完成中英文、320/360/390px 和桌面 fine/coarse-pointer 共 10 个场景、200 次真实组件平台选择，候选布局与 runtime 错误均为零。固定基线 `56dd6b9bcb5826f09abe36bed1ef561bb41ca20e` 完成相同场景并记录 477 条布局断言失败，以及 10 条严格识别、完整保留的既有 SVG arc 错误。attempt 1 在 Microsoft apt 源 403 时失败，未执行布局断言；不作为 RED。

[Artifact 16755278009](https://github.com/ranxi2001/sub2api/actions/runs/49296172572/artifacts/16755278009) 保留源码身份、完整 manifest 与前后截图；trace ZIP 仅在触发失败捕获路径时生成，成功场景不保存 trace。以上是绑定原始 capture SHA 的组件与真实 CSS 证据，不是生产数据、账号保存或后端持久化验收。归档不修改生产源码或取证脚本；归档提交仍需自己的主 CI 和独立审查，不把原取证 run 改称归档提交新执行的结果。历史重现须恢复此文件并重新核对 SHA、runner、工具链与依赖。

2026-11-17 从 `.github/workflows/` 迁出 32 份工作流。GitHub Actions 不加载本目录；文件原样保留，便于追溯旧 PR 的验收命令、固定基线和截图步骤。测试源码及取证脚本仍在原位置。

归档基线：`e3f238e3f`（production）。归档对象只包含已合并功能的专用分支验收、旧上游版本同步、历史截图和试用构建；当前开放 PR 的专用入口保留；另外归档仅允许在 `Wei-Shaw/sub2api` 执行的上游 CLA 工作流，它在本 fork 不提供检查。主 CI 继续执行后端 unit/integration、前端关键测试、lint、部署及发布辅助脚本检查。

| 工作流 | 历史关联 |
| --- | --- |
| [cla.yml](cla.yml) | 上游专用 CLA；本 fork 的两个 job 均被仓库条件排除 |
| [account-connection-timing.yml](account-connection-timing.yml) | [#602](https://github.com/ranxi2001/sub2api/pull/602) |
| [account-ops-selector.yml](account-ops-selector.yml) | [#837](https://github.com/ranxi2001/sub2api/pull/837) |
| [admin-usage-platform-filter.yml](admin-usage-platform-filter.yml) | [#836](https://github.com/ranxi2001/sub2api/pull/836) |
| [http2-stream-reset.yml](http2-stream-reset.yml) | [#833](https://github.com/ranxi2001/sub2api/pull/833)、[#846](https://github.com/ranxi2001/sub2api/pull/846) |
| [issue-582-regression.yml](issue-582-regression.yml) | [#592](https://github.com/ranxi2001/sub2api/pull/592) |
| [issue603-observability.yml](issue603-observability.yml) | [#604](https://github.com/ranxi2001/sub2api/pull/604) |
| [issue605-p1-repair.yml](issue605-p1-repair.yml) | [#606](https://github.com/ranxi2001/sub2api/pull/606) |
| [issue605-smart-protocol.yml](issue605-smart-protocol.yml) | [#606](https://github.com/ranxi2001/sub2api/pull/606) |
| [issue811-acl-followup.yml](issue811-acl-followup.yml) | [#828](https://github.com/ranxi2001/sub2api/pull/828) |
| [issue825-video-pricing.yml](issue825-video-pricing.yml) | [#826](https://github.com/ranxi2001/sub2api/pull/826) |
| [issue881-totp.yml](issue881-totp.yml) | [#882](https://github.com/ranxi2001/sub2api/pull/882) |
| [mature-channel-community-ops.yml](mature-channel-community-ops.yml) | [#850](https://github.com/ranxi2001/sub2api/pull/850) |
| [mature-provider-scope-proof.yml](mature-provider-scope-proof.yml) | [#850](https://github.com/ranxi2001/sub2api/pull/850) |
| [mature-provider-session-repair.yml](mature-provider-session-repair.yml) | [#850](https://github.com/ranxi2001/sub2api/pull/850) |
| [mature-review-repairs.yml](mature-review-repairs.yml) | [#850](https://github.com/ranxi2001/sub2api/pull/850) |
| [moderation-upstream-scope.yml](moderation-upstream-scope.yml) | [#848](https://github.com/ranxi2001/sub2api/pull/848) |
| [oauth-fallback-scope.yml](oauth-fallback-scope.yml) | [#797](https://github.com/ranxi2001/sub2api/pull/797) |
| [oauth-initial-ws-screenshots.yml](oauth-initial-ws-screenshots.yml) | [#749](https://github.com/ranxi2001/sub2api/pull/749) |
| [pelican-trial-build.yml](pelican-trial-build.yml) | `feat/pelican-schedule` 历史试用二进制构建 |
| [pool-capacity-regression.yml](pool-capacity-regression.yml) | [#569](https://github.com/ranxi2001/sub2api/pull/569) |
| [pr596-cooldown-ownership.yml](pr596-cooldown-ownership.yml) | [#596](https://github.com/ranxi2001/sub2api/pull/596) |
| [pr597-stream-timing.yml](pr597-stream-timing.yml) | [#597](https://github.com/ranxi2001/sub2api/pull/597)、[#599](https://github.com/ranxi2001/sub2api/pull/599) |
| [pr610-queue-timing.yml](pr610-queue-timing.yml) | [#610](https://github.com/ranxi2001/sub2api/pull/610) |
| [pr838-compat-count.yml](pr838-compat-count.yml) | [#838](https://github.com/ranxi2001/sub2api/pull/838) 的兼容性计数补修分支 |
| [qwen-platform.yml](qwen-platform.yml) | [#798](https://github.com/ranxi2001/sub2api/pull/798) |
| [request-timing-build.yml](request-timing-build.yml) | [#36](https://github.com/ranxi2001/sub2api/pull/36)、[#37](https://github.com/ranxi2001/sub2api/pull/37) |
| [twofa-import-parallel.yml](twofa-import-parallel.yml) | [#787](https://github.com/ranxi2001/sub2api/pull/787) |
| [upstream-v0219-regression.yml](upstream-v0219-regression.yml) | [#590](https://github.com/ranxi2001/sub2api/pull/590) |
| [upstream-v0220-regression.yml](upstream-v0220-regression.yml) | [#722](https://github.com/ranxi2001/sub2api/pull/722) |
| [upstream-v0221-regression.yml](upstream-v0221-regression.yml) | [#789](https://github.com/ranxi2001/sub2api/pull/789) |
| [upstream-v0221-ui.yml](upstream-v0221-ui.yml) | [#789](https://github.com/ranxi2001/sub2api/pull/789) |

主 CI 同时移除已合并分支的 `issue854-behavior`、`pelican-round-evidence`、`pr612-regressions`、`pr612-regressions-red` 以及质量模板、用户启用和 Issue854 的条件步骤；VIP 入账工作流也清除旧分支的两段 RED 步骤和 `source-format` job，保留 PostgreSQL GREEN 回归。原定义可从上述归档基线的 `.github/workflows/backend-ci.yml` 查阅。

上述 32 个入口已在 GitHub 登记为停用，历史运行记录保留。需要重跑历史验收时，在任务分支恢复所需文件到 `.github/workflows/`，先核对固定 SHA、分支条件、工具链、runner 和脚本路径，再按任务范围重新启用对应工作流。归档文件保留当时配置，不保证在新代码上直接可运行。常规回归优先并入主 CI；确需专用工作流时按相关路径触发，临时 RED/GREEN、截图或试用构建在任务完成后归档。

## Issue 985 Anthropic SSE integrity

[anthropic-stream-integrity-red-green.yml](anthropic-stream-integrity-red-green.yml)
retains the temporary fixed-production `dfcc6623` RED/GREEN workflow used by
[PR #987](https://github.com/ranxi2001/sub2api/pull/987). The immutable oracle ran
against the original checkout and clean candidates, with raw identity/test logs
in [run 44907259566](https://github.com/ranxi2001/sub2api/actions/runs/44907259566).
That run passed the strict RED/GREEN validator, race, real handlers, official SDK
accumulation, isolated PostgreSQL billing and ordinary server build.

The active `anthropic-stream-integrity.yml` retains the reusable path-triggered
GREEN/race/SDK/PostgreSQL/build gate and validator negative controls. Unit tests
also remain selected by main CI, whose integration job explicitly runs the PG
and official SDK fixtures. Archiving the fixed baseline does not mark PR review
or the current full CI complete; the PR stays Draft pending those gates.

## Issue 1032 payment fulfillment cancellation

[payment-fulfillment-cancellation.yml](payment-fulfillment-cancellation.yml)
preserves the completed fixed-baseline workflow from
[PR #1033](https://github.com/ranxi2001/sub2api/pull/1033), byte for byte.
Candidate `110fc0079754eb854e008a8330f42ba328d708d3` passed the strict
three-root/four-assertion behavioral RED against
`cf4e7b5085fa81396ee087282b3913efd88b9595`, then all ten new regression roots
and selected sibling regressions with race detection, including PostgreSQL
coupon coverage, in [run 45177612498](https://github.com/ranxi2001/sub2api/actions/runs/45177612498/job/137702821752).
[Artifact 14821140263](https://github.com/ranxi2001/sub2api/actions/runs/45177612498/artifacts/14821140263)
contains `source.txt`, `red.log` and `green.log`.

This directory does not run in Actions. Historical reproduction requires
restoring the workflow to `.github/workflows/` on a task branch and checking
the frozen source/fixtures, assertion line numbers, toolchain and PostgreSQL
setup; the archived configuration is not guaranteed to run on later source.
Tests remain in place for main CI. At archive time two full-CI jobs were still
pending: this focused evidence does not establish overall acceptance or
acceptance of the archive commit. Scope remains Refs #1032; historical recovery,
manual-compensation handling and the original incident remain unresolved.

## Issue #1177 客户体验专属验收收尾

本批归档只移动九个临时取证入口，并从 `group-quality-routing.yml` 拆出一次性 `actual-component` UI job；其 `routing-regression` 的 runner、命令、race、benchmark、超时和 artifact 原样保留在活动工作流。去掉该活动工作流的 UI 路径触发，仍覆盖全部 `backend/**`、工作流自身修改和手动执行。

以下记录绑定各原 PR 已成功的实际候选与 run。准备时十个 PR 仍为 OPEN，全部已触发检查仅为 SUCCESS/SKIPPED；工作流通过不等于 PR 已合并或截图附件已发布。原 #1182 可作为显式最终整合 PR，普通合入已全绿的其他九个原 head，保留原提交和祖先关系；父协调任务仍须确认最终 #1182 联合 CI 全绿、附件齐备后才执行合并。准备时本地审查提交尚未推送，也没有合并任何原 PR。不得通过归档失败或未完成的检查绕过验证。

| 归档入口 | 原 PR | 已成功候选 SHA | 成功取证 run | 范围 |
| --- | --- | --- | --- | --- |
| [customer-navigation-ui.yml](customer-navigation-ui.yml) | [#1182](https://github.com/ranxi2001/sub2api/pull/1182) | `ab79e1d0c751124109f3c64ecc2cad1b30eb1c31` | [47565991119](https://github.com/ranxi2001/sub2api/actions/runs/47565991119) | 客户分区、共享摘要入口、搜索及窄屏 |
| [customer-dashboard-ui.yml](customer-dashboard-ui.yml) | [#1184](https://github.com/ranxi2001/sub2api/pull/1184) | `a13246a20f662e7cac564e7a72f9c8d0e9b11e22` | [47556217308](https://github.com/ranxi2001/sub2api/actions/runs/47556217308) | 仪表盘布局、指标、平台额度 |
| [customer-summary-ui.yml](customer-summary-ui.yml) | [#1180](https://github.com/ranxi2001/sub2api/pull/1180) | `c3434117b75673d1d0644f0f2f1442f3353df9ae` | [47565510078](https://github.com/ranxi2001/sub2api/actions/runs/47565510078) | 摘要隔离、加载骨架、失败恢复和重载 |
| [connect-hub-ui.yml](connect-hub-ui.yml) | [#1186](https://github.com/ranxi2001/sub2api/pull/1186) | `57ea89b543f80ab97cbe8e20c25db23bd7dc1528` | [47555770782](https://github.com/ranxi2001/sub2api/actions/runs/47555770782) | 客户端、Key选择和原配置弹窗 |
| [issue1177-billing.yml](issue1177-billing.yml) | [#1185](https://github.com/ranxi2001/sub2api/pull/1185) | `f9677aa3cf26149a9d0efcefa3efc6bbaa668590` | [47565992357](https://github.com/ranxi2001/sub2api/actions/runs/47565992357) | 原订单、兑换和余额同步 |
| [usage-troubleshooting.yml](usage-troubleshooting.yml) | [#1187](https://github.com/ranxi2001/sub2api/pull/1187) | `a920c0f2fdc6590c5e1f8b818da381d3026d6227` | [47556568197](https://github.com/ranxi2001/sub2api/actions/runs/47556568197) | 用量错误、请求ID和工单草稿 |
| [customer-mobile-evidence.yml](customer-mobile-evidence.yml) | [#1179](https://github.com/ranxi2001/sub2api/pull/1179) | `ec74e0e0de20be6705b36dc9e1631650d039c414` | [47555368904](https://github.com/ranxi2001/sub2api/actions/runs/47555368904) | 窄屏、键盘、焦点和弹层 |
| [theme-presets-ui.yml](theme-presets-ui.yml) | [#1183](https://github.com/ranxi2001/sub2api/pull/1183) | `28f7e2091b34d4d6810ac19e8dba07af7089ec7d` | [47555601548](https://github.com/ranxi2001/sub2api/actions/runs/47555601548) | 五套主题、明暗、站点默认和用户覆盖 |
| [frontend-loading-evidence.yml](frontend-loading-evidence.yml) | [#1181](https://github.com/ranxi2001/sub2api/pull/1181) | `3eaa81ce710caae0bea7cbe41c456886014d260d` | [47554833074](https://github.com/ranxi2001/sub2api/actions/runs/47554833074) | 固定基线体积测量、异步语言与页面加载 |
| [group-quality-routing-ui.yml](group-quality-routing-ui.yml) | [#1188](https://github.com/ranxi2001/sub2api/pull/1188) | `c316356e32631f979a21881685004699b7d67750` | [47556121794](https://github.com/ranxi2001/sub2api/actions/runs/47556121794) | 真实路由设置组件；活动race/benchmark另保留 |

可复用回归保留：根 `Makefile` 的 `FRONTEND_CRITICAL_VITEST` 去重补入原专属命令独占的 37 个 spec，覆盖仪表盘/接入/账单/排障、主题、移动键盘和异步语言；已有导航/摘要/Key/兑换/工单等关键用例不重复追加。主前端继续执行 lint、typecheck 和关键集。用量错误后端用例仍处于主 CI 全量 unit 包范围，路由 race/benchmark 持续 gate 不变。

[客户组合流程脚本](../scripts/customer-flow-evidence.mjs)与[说明](../../docs/screenshots/customer-navigation/README.md)、其余 `.github/scripts/` 和所有应用测试保持原位。固定整合树 `f79377cb6d58dbeace8299ca6abc8fd6f6716afd` 的授权本机完整 dist 组合验收通过三场景、21 PNG：真实 App/router/stores/layout、侧栏接入选 Key、账单订单/模拟兑换、用量错误、暖橙明暗及 390px；零 pageerror、未登记 API 和外部请求。该证据是虚构 HTTP 数据的客户端验收，不是生产、真实支付或数据库验收；原始 PNG 不入 Git，由父协调任务附到 PR。

本地审查树从上述固定整合树普通合入导航 `ab79e1d0c751124109f3c64ecc2cad1b30eb1c31` 与 production `94578495d614a01ebcb04c8cbf8c871215b67885`，并补普通合入账单最终 `f9677aa3cf26149a9d0efcefa3efc6bbaa668590`，十个最终 PR head 均为祖先，以 `5b43db217e3d4ae00eb3b386537e0570e006b425` 为补丁基线。#1191 已删除的 14 份历史入口保持删除。本补丁不修改应用源码、取证脚本、测试内容、主 CI、安全扫描或发布检查定义。

路径复核同时修正既有关键集的三个死引用：`OpenAISessionExportDialog.spec.ts` 使用实际 `components/account/` 路径；`LatencyObservabilityPanel.spec.ts` 与 `UsageTimingDialog.spec.ts` 已随 `e4e4fa1ad1bf094ea844ad259bbe74f6cb02ac79` 退役功能删除，仅移除遗留命令参数，不删除测试源码或省略仍存在的回归。
