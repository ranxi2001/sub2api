<div align="center">

<img src="assets/logo-icon.png" alt="Sub2API Logo" width="128" />

# Sub2API

[![Go](https://img.shields.io/badge/Go-1.27.4-00ADD8.svg)](https://golang.org/)
[![Vue](https://img.shields.io/badge/Vue-3.4+-4FC08D.svg)](https://vuejs.org/)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-15+-336791.svg)](https://www.postgresql.org/)
[![Redis](https://img.shields.io/badge/Redis-7+-DC382D.svg)](https://redis.io/)
[![Docker](https://img.shields.io/badge/Docker-Ready-2496ED.svg)](https://www.docker.com/)


**tosky.io 维护的 Sub2API 独立分支**

围绕智能运维、团队协作、用户体验、白标分站与多节点运行持续维护，按需同步上游并独立发布生产版本。

[平台](https://tosky.io/) · [使用文档](https://tosky.io/docs/) · [版本下载](https://github.com/ranxi2001/sub2api/releases) · [问题反馈](https://github.com/ranxi2001/sub2api/issues)

[维护方向](#本仓库的维护方向) · [快速开始](#快速开始) · [核心功能](#核心功能) · [贡献与协作](#贡献与协作)

中文 | [English](README_EN.md) | [日本語](README_JA.md)

</div>

> 可选的[公开资料出口](README_PUBLIC_TRANSIT_CN.md)提供模型价格、分组倍率、缓存命中和可用性快照。

## 项目概述

Sub2API 是一个 AI API 网关平台，统一管理上游账号、模型接入、API Key、请求调度和用量计费。本 fork 在网关能力之上，持续完善管理员日常运维、团队协作、客户自助服务和多站点运营。

## 本仓库的维护方向

本仓库是 `ranxi2001/sub2api` 的独立生产 fork，基于 [Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api) 按需同步。应用功能和独立发布以 `production` 分支为准，重点维护以下方向：

| 方向 | 持续维护的能力 |
| --- | --- |
| **智能运维** | 将账号质量检测、性能监控、模型隔离、失败处置与恢复记录集中到日常运维流程；AI 运维结合分组、模型、时间窗和错误证据提供诊断建议，支持受控审批、动作记录与应急备用策略。[质量运维](docs/account-quality-operations.md) · [性能监控](docs/account-performance-monitor.md) · [AI 运维](docs/ai-ops-codex.md) |
| **团队协作** | 团队工作台提供成员与邀请、拥有者／管理员／成员权限、共享钱包、团队 API Key、成员配额上限、用量归因和账单，支持团队统一管理接入与消费。入口：用户侧「团队协作」，管理员「智能运维 → 团队分站」。 |
| **UI 与客户体验** | 持续整理客户工作台和管理后台的导航、表格、筛选与详情，完善接入向导、API Key 管理、模型广场、充值账单和自助排障；维护主题、深浅色、移动端布局、加载与失败重试状态。[接入教程](docs/新人入门-使用Sub2API.md) |
| **白标分站** | 支持分站申请与审核、自有品牌与域名、域名所有权验证、渠道与进货／售价倍率、客户与收益账本；主站统一收款并登记差价结算。入口：用户侧「白标分站」，管理员「智能运维 → 团队分站」。域名验证后仍需配置解析与 HTTPS，登记结算不会自动打款。 |
| **负载均衡与多节点运维** | 「智能运维 → 负载均衡」汇总本站节点版本、资源、在途请求、网络与数据库／Redis 状态；接入独立执行器后支持节点排空、恢复接流量和正式产物滚动升级。外部负载均衡需使用 `/readyz`，升级前检查数据库兼容性；持续维护多节点会话归属与部署验证。[多机部署与验收](deploy/traffic/README.md) · [会话归属与边界](docs/multi-host-session-owner.md) |
| **错误记录与可观测性** | 管理端按账号、分组、模型、客户端／上游状态和错误原因聚合记录，关联用量与告警；用户端提供错误详情、请求关联 ID、脱敏诊断摘要与工单入口。区分上游失败、本站拒绝、客户端取消和流内错误，保留未知状态；错误记录数不直接当作请求失败率。[错误报表与告警](docs/ops-alert-error-report.md) |
| **渠道、定价与媒体管理** | 维护多平台账号与模型路由、模型广场展示、成本与客户售价、缓存和服务档位计费，以及图片／视频账号、分组与价卡管理。[媒体生成](docs/media-generation.md) · [UltraFast 计费](docs/openai-ultrafast-billing.md) |

AI 运维默认只读、生产控制默认关闭；诊断服务、部署开关、管理员策略与急停共同约束执行范围。多节点传播、自动执行和恢复效果以对应文档的支持范围及实际验收为准。

同时长期维护以下兼容能力：

- **DeepSeek 与 Codex**：Responses / Chat Completions 转换、工具历史、上下文压缩与 SSE 输出格式兼容；配置模型映射后可通过 API Key 分组切换接入。[操作教程](https://tosky.io/docs/?doc=deepseek-switch-group)
- **Mihomo 与账号出口**：订阅、动态代理、节点状态，以及从订阅节点或动态代理单条／批量添加静态代理，为账号配置固定业务出口。[操作说明](docs/mihomo-static-node-proxies.md)
- **Excel / Basispoints**：模型级 BPS 路由、图片中转、结构化输出、工具历史和传输恢复；托管工具回退及加密任务续接按通道支持范围处理。[BPS 配置](docs/excel-bps.md) · [加密任务恢复](docs/openai-agent-continuation.md)

上游更新按提交引入并保留 fork 定制，通过 PR 审查与对应 CI 后合并；不以 upstream tag 覆盖生产历史。安装、镜像和升级使用本仓库的 [Release](https://github.com/ranxi2001/sub2api/releases)，源码合并、正式发布与线上部署分别记录。

## 社区交流群

欢迎正在部署、使用或维护 Sub2API 的朋友加入 QQ 群「中转技术交流」（群号 **1004036018**），交流部署实践、协议兼容、出口代理和功能改进。也欢迎参与问题复现、测试、文档补充和 Pull Request，一起维护这个独立分支。

<table>
<tr>
<td align="center" width="50%">
  <img src="assets/community/qq-relay-tech-group.png" alt="QQ 群：中转技术交流，群号 1004036018" width="71%" />
  <br />
  加入 QQ 群「中转技术交流」
</td>
<td align="center" width="50%">
  <img src="assets/community/coffee-reward.png" alt="支付宝和微信赞赏码：如果帮到大家可以打赏咖啡" width="100%" />
  <br />
  如果帮到大家可以打赏咖啡！
</td>
</tr>
</table>

二维码长期有效。需要长期留档、报告问题或讨论具体改动时，请使用 [Issues](https://github.com/ranxi2001/sub2api/issues)。

## 合作伙伴

感谢合作伙伴支持 Sub2API：

- [FlewIP](https://flewip.com/?utm_source=sub2api&utm_medium=referral&utm_campaign=sub2api)：覆盖 190 多个国家的住宅与静态 ISP 代理，支持轮换／粘性会话和 HTTP(S)/SOCKS5，可用于网页抓取、AI 工作流、自动化、SEO 监控与电商调研。住宅代理低至 $0.18/GB，美国静态 ISP 代理低至 $2/IP/月，并提供免费试用。
- [Modelflare](https://modelflare.dev/zh/sign-up?utm_source=github&utm_campaign=sub2api)：由美国 Havenbyte LLC 运营，支持 GPT、Claude、Gemini、Grok 等模型及 40 多种图片和视频模型。部分 OpenAI 分组提供每日 65%、75%、85% 缓存命中率保障及差额补偿；单笔充值 US$20 可解锁 0.015 倍 GPT 分组，US$50 可解锁 0.03 倍 Claude 分组。

## 快速开始

新人部署、官方版替换、Excel / BPS 配置和质量运维步骤，请阅读[新人入门文档](docs/新人入门.md)。

账号检测、失败处置和自动恢复，请阅读[质量运维](docs/account-quality-operations.md)；BPS OAuth 登录、工具兼容和 403 恢复配置，请阅读[Excel / BPS 协议](docs/excel-bps.md)。

账号性能阈值、独立暂停与人工解除见[账号性能监控](docs/account-performance-monitor.md)；分组证据、AI 诊断和受控执行见 [AI 运维](docs/ai-ops-codex.md)。

已经托管账号或完成部署，想在 Codex 中使用？请阅读[新人入门：使用 Sub2API 接入 Codex](docs/新人入门-使用Sub2API.md)，按步骤创建 API Key、配置 Cockpit Tools 并验证调用。


## 核心功能

- **多平台接入与模型路由** — 管理 OAuth、API Key 等上游账号，统一接入 OpenAI、Anthropic、Gemini 等协议并配置模型映射。
- **调度与容量控制** — 粘性会话、账号选择、故障转移、模型隔离，以及用户／账号／API Key 并发、等待队列和速率限制。
- **智能运维与错误追踪** — 质量检测、性能监控、AI 诊断、错误报表、告警与恢复记录，帮助定位问题并追踪处置结果。
- **团队与分站** — 团队共享钱包和成员配额，白标品牌、域名、渠道定价与差价结算，按角色和站点控制访问范围。
- **客户工作台与管理 UI** — 接入引导、API Key、模型广场、用量、账单、工单，配合主题和移动端适配。
- **多节点管理** — 查看节点健康、版本和依赖状态，配合执行器完成排空、恢复与滚动升级。
- **精确计费与媒体价卡** — Token、缓存及服务档位计费，图片／视频按张、按秒或按次计价，用量与成本分别记录。
- **内置支付系统** — EasyPay 易支付、支付宝官方、微信官方与 Stripe，支持用户自助充值（[配置指南](docs/PAYMENT_CN.md)）。
- **USDT / USDC 支付** — 内置 BEpusdt 引擎，支持钱包管理、故障补扫、多网络充值与订阅购买，保留外接网关和幂等入账（[配置指南](docs/BEPUSDT_PAYMENT.md)）。
- **外部系统集成** — 支持 iframe 嵌入外部系统，扩展管理后台。

### OpenAI API Key 的 UltraFast 档位计费

账号新增/编辑页提供默认关闭的 **UltraFast 档位计费** 开关。开启后，按该账号所有有价 token 模型的上游响应 `service_tier` 结算；`ultrafast` 使用标准单价×6，包含缓存读写，再应用有效账号/分组倍率。响应未返回档位时按请求档位回退，该开关不强制上游加速。

客户端明确请求 `ultrafast` 且最终仍按该档位结算时，关闭此开关也按6倍收费。开关控制是否采用上游响应升档，不豁免客户端请求的 UltraFast 价格。配置字段、响应降档、长上下文和计费范围见 [UltraFast 账号计费说明](docs/openai-ultrafast-billing.md)。

### Anthropic API Key 客户端模拟与计费

创建或编辑 Anthropic API Key 账号时, 可开启 "模拟 Claude Code 客户端", 为要求 Claude Code 客户端的上游补齐缺失的请求头, system 身份句和会话信息. 原有 system 指令及缓存断点会保留, count_tokens 仅补请求头. 此选项与 "抹除 Claude Code 身份" 互斥, 同时存储为开启时以抹除身份为准. 身份句可能影响模型自述.

管理员可单独选择 "按模型估算扣除身份句 token". 默认关闭, 按上游用量正常计费. 开启后, 仅在网关实际补入身份句时估算扣除约 14-24 个输入或缓存 token, 不修改返回客户端的 usage. 型号别名, 上游分词器和混合缓存会影响估算准确度; 需要按上游原始用量结算时, 保持此开关关闭.

对应账号 extra 配置为 `anthropic_mimic_claude_code` 和 `anthropic_mimic_claude_code_deduct_tokens`, 均默认 `false`. 关闭模拟或开启抹除身份时, 页面同时清除估算扣减设置.

### 首次初始化管理员

全新自动安装时，`ADMIN_EMAIL` 和 `ADMIN_PASSWORD` 留空会生成随机登录邮箱和密码，可从首次启动日志中的 `Generated admin` 获取。显式指定时，邮箱必须符合登录格式，密码必须为 8–72 字节。已有管理员或已有用户的部署跳过创建与此项校验。详细配置见 [部署说明](deploy/README.md)。

## API Key 并发等待队列

当 API Key 设置了大于 `0` 的 `concurrency_limit` 时，达到上限后的新请求会在原连接上等待空闲槽位。默认值 `0` 不增加 Key 级并发限制。等待策略是全局配置，进程启动时读取：

```yaml
gateway:
  api_key_queue:
    max_waiting: 5
    timeout_seconds: 30
```

| 环境变量 | 默认值 | 说明 |
|----------|--------|------|
| `GATEWAY_API_KEY_QUEUE_MAX_WAITING` | `5` | 每个受限 Key 允许额外等待的请求数；`0` 关闭 Key 排队。 |
| `GATEWAY_API_KEY_QUEUE_TIMEOUT_SECONDS` | `30` | 单个请求最长等待秒数，必须为正整数。 |

- 等待名额按 Key 独立计算，不保证 FIFO；`concurrency_limit: 0` 的 Key 不进入队列。
- 队列用于 HTTP/SSE、OpenAI Responses WebSocket 每轮请求和 Live 创建的 Key 准入，与用户级、账号级等待限制独立。
- 等待期间复核 Key、用户及当前请求的模型/能力权限。Key 换组、平台或计费模式变化返回可重试的 `503` / `API_KEY_GROUP_CHANGED`。WebSocket 鉴权/权限失败以 `1008` 关闭，容量或临时服务错误以 `1013` 关闭。
- 关闭排队时达到上限返回 `429` / `gateway_concurrency_limit`；队列满返回 `429` / `api_key_queue_full`；等待超时返回 `429` / `api_key_queue_timeout`。
- 两个配置值必须为整数；负数、小数、非法字符串或超出范围会阻止启动。即使关闭排队，超时也必须为正数。
- 修改 Compose `.env` 后需要重建容器以更新环境变量。调大等待时间时，需要确认客户端及反向代理的首字节超时。
- 升级自动应用 `237_add_api_key_concurrency_limit.sql`，旧 Key 默认为 `0`。回退二进制不会撤销数据库新增字段。

### 中转 API Key 的上游 429

- OpenAI 平台普通 API Key 收到上游 429 时，使用管理端已有的“429 兜底冷却”设置（默认启用、5 秒），不再把透传的 ChatGPT/Codex 周窗口、`resets_at` 或使用率快照写成整个 Key 的配额状态。关闭该设置时不新增本地兜底冷却，上游错误仍按原有响应与故障转移逻辑处理。
- OAuth / Setup Token 保留真实配额窗口；Ollama Cloud、国产供应商和 OpenCode Go 的已识别专用配额逻辑，以及池模式、自定义错误策略和显式临时停调规则，仍按原有优先级处理。
- 管理端测试 API Key 时，不再用透传的 ChatGPT 429 重置时间更新 Key 的调度状态。升级不会自动清理此前已写入的长冷却；核实状态后可使用管理端恢复功能处理。

## 技术栈

| 组件 | 技术 |
|------|------|
| 后端 | Go 1.27.5, Gin, Ent |
| 前端 | Vue 3.4+, Vite 5+, TailwindCSS |
| 数据库 | PostgreSQL 15+ |
| 缓存/队列 | Redis 6.0+ |
| API 协议 | OpenAI Responses / Chat Completions、Anthropic Messages、Gemini、SSE、WebSocket |
| 调度与可靠性 | 粘性会话、并发控制、限流、故障转移、模型隔离与冷却 |
| 观测与运维 | 结构化日志、请求分段耗时、健康检查、Mihomo 出口与 systemd |
| 交付与质量 | Docker Compose、GitHub Actions、Go 单元测试、前端类型检查与构建 |

## 贡献与协作

欢迎围绕智能运维、团队与分站、UI 与客户体验、负载均衡、错误记录、协议兼容和支付计费提交改进。高质量贡献应尽量保持边界清晰，并在 PR 中说明请求路径、状态变化、兼容性影响和验证证据。

开始前请阅读 [贡献指南](CONTRIBUTING.md)：包含最小复现、日志脱敏、开发环境、验证命令和 PR 流程。[提交 Issue](https://github.com/ranxi2001/sub2api/issues/new/choose) 时可选择 Bug、功能建议、文档或使用问题表单；提交 PR 时按模板填写行为变化和实际验证结果。

建议按以下方式提交：

- **协议与网关**：补充请求/响应样例，覆盖流式终止、工具调用、重试和上游错误映射。
- **调度与账号**：说明候选筛选、粘性状态、并发占用、冷却窗口和故障转移行为，避免改变幂等语义。
- **后台与配置**：同步前后端类型、默认值、权限边界和迁移兼容性。
- **运维与部署**：提供离线或 mock 验证，不在 PR 中写入 Token、ticket、代理凭据或生产配置。
- **验证与审查**：列出实际运行的测试、构建或脚本检查；未运行的检查不要标记为通过。

感谢向本 fork 提交并合入 PR 的贡献者。以下名单截至 **2026-12-11**，按本仓库 **1,038 个已合并 PR** 的作者统计，共 **49 位**；按已合并 PR 数量降序排列，同数时按 GitHub 用户名排序（忽略大小写）。头像提示包含对应数量，后续贡献以 [GitHub 已合并 PR](https://github.com/ranxi2001/sub2api/pulls?q=is%3Apr+is%3Amerged) 为准。

<p>
  <a href="https://github.com/ranxi2001"><img src="https://avatars.githubusercontent.com/u/77790009?v=4" width="56" height="56" alt="Onefly" title="ranxi2001 · 747 个已合并 PR" /></a>
  <a href="https://github.com/akihitohyh"><img src="https://avatars.githubusercontent.com/u/79531840?v=4" width="56" height="56" alt="akihitohyh" title="akihitohyh · 75 个已合并 PR" /></a>
  <a href="https://github.com/seanshigit"><img src="https://avatars.githubusercontent.com/u/275431760?v=4" width="56" height="56" alt="seanshigit" title="seanshigit · 39 个已合并 PR" /></a>
  <a href="https://github.com/blackdm666"><img src="https://avatars.githubusercontent.com/u/67053678?v=4" width="56" height="56" alt="老黑" title="blackdm666 · 23 个已合并 PR" /></a>
  <a href="https://github.com/ambi-vip"><img src="https://avatars.githubusercontent.com/u/46626203?v=4" width="56" height="56" alt="ambi-vip" title="ambi-vip · 21 个已合并 PR" /></a>
  <a href="https://github.com/Keegan920"><img src="https://avatars.githubusercontent.com/u/142722862?v=4" width="56" height="56" alt="Keegan920" title="Keegan920 · 13 个已合并 PR" /></a>
  <a href="https://github.com/Yukino-Akane"><img src="https://avatars.githubusercontent.com/u/264339178?v=4" width="56" height="56" alt="Yukino-Akane" title="Yukino-Akane · 11 个已合并 PR" /></a>
  <a href="https://github.com/akayedi"><img src="https://avatars.githubusercontent.com/u/90334896?v=4" width="56" height="56" alt="akayedi" title="akayedi · 9 个已合并 PR" /></a>
  <a href="https://github.com/Entropy-Enthalpy"><img src="https://avatars.githubusercontent.com/u/55441397?v=4" width="56" height="56" alt="Entropy-Enthalpy" title="Entropy-Enthalpy · 7 个已合并 PR" /></a>
  <a href="https://github.com/psyche314"><img src="https://avatars.githubusercontent.com/u/180074435?v=4" width="56" height="56" alt="psyche314" title="psyche314 · 7 个已合并 PR" /></a>
  <a href="https://github.com/ArnonEnbar"><img src="https://avatars.githubusercontent.com/u/283584785?v=4" width="56" height="56" alt="ArnonEnbar" title="ArnonEnbar · 6 个已合并 PR" /></a>
  <a href="https://github.com/danvilig"><img src="https://avatars.githubusercontent.com/u/230506945?v=4" width="56" height="56" alt="danvilig" title="danvilig · 6 个已合并 PR" /></a>
  <a href="https://github.com/QQQHHHDDD"><img src="https://avatars.githubusercontent.com/u/51820811?v=4" width="56" height="56" alt="QQQHHHDDD" title="QQQHHHDDD · 6 个已合并 PR" /></a>
  <a href="https://github.com/spake404"><img src="https://avatars.githubusercontent.com/u/123435269?v=4" width="56" height="56" alt="spake404" title="spake404 · 6 个已合并 PR" /></a>
  <a href="https://github.com/Cd1s"><img src="https://avatars.githubusercontent.com/u/135119404?v=4" width="56" height="56" alt="Cd1s" title="Cd1s · 4 个已合并 PR" /></a>
  <a href="https://github.com/loserzero-7"><img src="https://avatars.githubusercontent.com/u/177290228?v=4" width="56" height="56" alt="loserzero-7" title="loserzero-7 · 4 个已合并 PR" /></a>
  <a href="https://github.com/luotao21"><img src="https://avatars.githubusercontent.com/u/26992062?v=4" width="56" height="56" alt="luotao21" title="luotao21 · 4 个已合并 PR" /></a>
  <a href="https://github.com/ZASENJC"><img src="https://avatars.githubusercontent.com/u/65362072?v=4" width="56" height="56" alt="ZASENJC" title="ZASENJC · 4 个已合并 PR" /></a>
  <a href="https://github.com/289989142"><img src="https://avatars.githubusercontent.com/u/63082228?v=4" width="56" height="56" alt="289989142" title="289989142 · 3 个已合并 PR" /></a>
  <a href="https://github.com/AI8888-SHOP"><img src="https://avatars.githubusercontent.com/u/297756662?v=4" width="56" height="56" alt="AI8888-SHOP" title="AI8888-SHOP · 3 个已合并 PR" /></a>
  <a href="https://github.com/damian2848"><img src="https://avatars.githubusercontent.com/u/55676325?v=4" width="56" height="56" alt="damian2848" title="damian2848 · 3 个已合并 PR" /></a>
  <a href="https://github.com/Roins-hub"><img src="https://avatars.githubusercontent.com/u/205754028?v=4" width="56" height="56" alt="Roins-hub" title="Roins-hub · 3 个已合并 PR" /></a>
  <a href="https://github.com/zhang2580384"><img src="https://avatars.githubusercontent.com/u/214616591?v=4" width="56" height="56" alt="zhang2580384" title="zhang2580384 · 3 个已合并 PR" /></a>
  <a href="https://github.com/EdmundMad0309"><img src="https://avatars.githubusercontent.com/u/122854730?v=4" width="56" height="56" alt="EdmundMad0309" title="EdmundMad0309 · 2 个已合并 PR" /></a>
  <a href="https://github.com/InCerryGit"><img src="https://avatars.githubusercontent.com/u/36690780?v=4" width="56" height="56" alt="InCerryGit" title="InCerryGit · 2 个已合并 PR" /></a>
  <a href="https://github.com/LeeSssong"><img src="https://avatars.githubusercontent.com/u/37948462?v=4" width="56" height="56" alt="LeeSssong" title="LeeSssong · 2 个已合并 PR" /></a>
  <a href="https://github.com/stl25"><img src="https://avatars.githubusercontent.com/u/317681732?v=4" width="56" height="56" alt="stl25" title="stl25 · 2 个已合并 PR" /></a>
  <a href="https://github.com/wuwu131452011"><img src="https://avatars.githubusercontent.com/u/165636850?v=4" width="56" height="56" alt="wuwu131452011" title="wuwu131452011 · 2 个已合并 PR" /></a>
  <a href="https://github.com/abcgoodwei"><img src="https://avatars.githubusercontent.com/u/35887090?v=4" width="56" height="56" alt="abcgoodwei" title="abcgoodwei · 1 个已合并 PR" /></a>
  <a href="https://github.com/alanbulan"><img src="https://avatars.githubusercontent.com/u/140389107?v=4" width="56" height="56" alt="alanbulan" title="alanbulan · 1 个已合并 PR" /></a>
  <a href="https://github.com/ape-ming"><img src="https://avatars.githubusercontent.com/u/30568607?v=4" width="56" height="56" alt="ape-ming" title="ape-ming · 1 个已合并 PR" /></a>
  <a href="https://github.com/BeterXie"><img src="https://avatars.githubusercontent.com/u/30471270?v=4" width="56" height="56" alt="BeterXie" title="BeterXie · 1 个已合并 PR" /></a>
  <a href="https://github.com/buluw"><img src="https://avatars.githubusercontent.com/u/45087912?v=4" width="56" height="56" alt="buluw" title="buluw · 1 个已合并 PR" /></a>
  <a href="https://github.com/Coke165"><img src="https://avatars.githubusercontent.com/u/259744923?v=4" width="56" height="56" alt="Coke165" title="Coke165 · 1 个已合并 PR" /></a>
  <a href="https://github.com/creamtea47"><img src="https://avatars.githubusercontent.com/u/16631927?v=4" width="56" height="56" alt="creamtea47" title="creamtea47 · 1 个已合并 PR" /></a>
  <a href="https://github.com/Even1997"><img src="https://avatars.githubusercontent.com/u/95899304?v=4" width="56" height="56" alt="Even1997" title="Even1997 · 1 个已合并 PR" /></a>
  <a href="https://github.com/Flock-YT"><img src="https://avatars.githubusercontent.com/u/109157284?v=4" width="56" height="56" alt="Flock-YT" title="Flock-YT · 1 个已合并 PR" /></a>
  <a href="https://github.com/Lanyang1176"><img src="https://avatars.githubusercontent.com/u/187152708?v=4" width="56" height="56" alt="Lanyang1176" title="Lanyang1176 · 1 个已合并 PR" /></a>
  <a href="https://github.com/liushuangxi-1201"><img src="https://avatars.githubusercontent.com/u/73732934?v=4" width="56" height="56" alt="liushuangxi-1201" title="liushuangxi-1201 · 1 个已合并 PR" /></a>
  <a href="https://github.com/Mickey0811"><img src="https://avatars.githubusercontent.com/u/49522921?v=4" width="56" height="56" alt="Mickey0811" title="Mickey0811 · 1 个已合并 PR" /></a>
  <a href="https://github.com/mracry"><img src="https://avatars.githubusercontent.com/u/112537993?v=4" width="56" height="56" alt="mracry" title="mracry · 1 个已合并 PR" /></a>
  <a href="https://github.com/qfkj99"><img src="https://avatars.githubusercontent.com/u/54947503?v=4" width="56" height="56" alt="qfkj99" title="qfkj99 · 1 个已合并 PR" /></a>
  <a href="https://github.com/sylarchen1389"><img src="https://avatars.githubusercontent.com/u/43306063?v=4" width="56" height="56" alt="sylarchen1389" title="sylarchen1389 · 1 个已合并 PR" /></a>
  <a href="https://github.com/Terry1321"><img src="https://avatars.githubusercontent.com/u/41000037?v=4" width="56" height="56" alt="Terry1321" title="Terry1321 · 1 个已合并 PR" /></a>
  <a href="https://github.com/Undertone0809"><img src="https://avatars.githubusercontent.com/u/72488598?v=4" width="56" height="56" alt="Undertone0809" title="Undertone0809 · 1 个已合并 PR" /></a>
  <a href="https://github.com/wangbuliuxing714"><img src="https://avatars.githubusercontent.com/u/190070575?v=4" width="56" height="56" alt="wangbuliuxing714" title="wangbuliuxing714 · 1 个已合并 PR" /></a>
  <a href="https://github.com/XueHua-s"><img src="https://avatars.githubusercontent.com/u/97370135?v=4" width="56" height="56" alt="XueHua-s" title="XueHua-s · 1 个已合并 PR" /></a>
  <a href="https://github.com/yuanyuan19"><img src="https://avatars.githubusercontent.com/u/120552623?v=4" width="56" height="56" alt="yuanyuan19" title="yuanyuan19 · 1 个已合并 PR" /></a>
  <a href="https://github.com/zhoumooooo"><img src="https://avatars.githubusercontent.com/u/271002711?v=4" width="56" height="56" alt="zhoumooooo" title="zhoumooooo · 1 个已合并 PR" /></a>
</p>

同时感谢 [Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api) 及其[上游贡献者](https://github.com/Wei-Shaw/sub2api/graphs/contributors)。上面的名单仅统计直接向本 fork 提交的已合并 PR，不代表包含上游代码在内的全部贡献。

---


## ⚠️ 重要提醒

使用本项目前，请务必仔细阅读以下内容：

- **🚨 服务条款风险**：使用本项目可能违反 Anthropic 等上游服务商的服务条款。请在使用前仔细阅读相关服务商的用户协议，由此产生的一切风险由用户自行承担。
- **⚖️ 合规使用**：请在符合您所在国家或地区法律法规的前提下使用本项目，严禁将其用于任何违法违规用途。
- **📖 免责声明**：本项目仅供技术学习与研究使用，作者不对因使用本项目导致的账户封禁、服务中断、数据丢失或其他任何直接或间接损失承担责任。
- **🚫 无商业授权**：本项目从未授权任何个人或组织基于本项目开展任何形式的商业化运营。任何以本项目名义或基于本项目从事的商业行为均与本项目及其开发者无关，由此产生的一切纠纷、损失和法律责任由行为主体自行承担。

## 图片与视频管理

管理员可从侧栏「媒体生成」集中管理图片、视频账号、分组及按张／按秒／按次价卡。协议平台、已有 Key 与任务绑定保留，详见 [媒体生成管理](docs/media-generation.md)。

## OpenAI 图片输出格式

OAuth / Setup Token 的 GPT Image 1.5、2、2.5、2.6 图片请求以映射后模型调用 Codex 原生端点；2.6 之前的模型保留端点 404/405 时回退 Responses，2.6 不回退。`output_format` / `output_compression` 透传不保证上游按指定格式输出：请求 JPEG/SVG 仍可能返回 4xx 或 HTTP 200、`output_format: "png"` 及 PNG 内容，包括已报告的 `gpt-image-2.5-flare` JPEG 请求。保存或交付前，应核对返回字段（含图片项字段）和真实图片格式，以实际格式设置扩展名和 MIME。成功响应保留状态、内容及 usage；格式不符仍可能计费，自动重试可能重复生成并计费。

## Asynchronous Image Tasks

Long-running OpenAI/Grok image generation and editing can be submitted through `/v1/images/generations/async` or `/v1/images/edits/async`, then polled at `/v1/images/tasks/{task_id}` without holding a CDN connection open. See [Asynchronous Image Tasks](docs/ASYNC_IMAGE_TASKS.md) for request and response examples.

---

## Grok / xAI Support

Sub2API supports both Grok subscription accounts through xAI OAuth and standard xAI API-key accounts. Both account types forward OpenAI-compatible Responses traffic to xAI.

### Supported Scope

- Platform name: `grok`
- Account types: OAuth subscription accounts and xAI API-key accounts
- Public Responses targets: `/v1/responses`, `/responses`, and `/backend-api/codex/responses`, forwarded to the Grok subscription proxy for OAuth accounts or `https://api.x.ai/v1/responses` for API-key accounts
- Public Claude-compatible target: `/v1/messages`, converted to xAI Responses and returned as Anthropic Messages output for Claude CLI style clients
- Public Chat Completions targets: `/v1/chat/completions` and `/chat/completions`, forwarded to the account-type-specific xAI upstream
- Codex CLI style Responses WebSocket ingress is accepted on the Responses targets and bridged to xAI HTTP/SSE Responses upstream
- Text models: `grok-4.5`, `grok-4.3`, `grok-build-0.1`, `grok-composer-2.5-fast`, `grok-4.20-0309-reasoning`, `grok-4.20-0309-non-reasoning`, and `grok-4.20-multi-agent-0309`
- Media targets for Grok groups: `/v1/images/generations`, `/images/generations`, `/v1/images/edits`, `/images/edits`, `/v1/videos/generations`, `/videos/generations`, `/v1/videos/edits`, `/videos/edits`, `/v1/videos/extensions`, `/videos/extensions`, `/v1/videos/{request_id}`, and `/videos/{request_id}`. Generation, editing, and extension requests require the group image-generation permission.
- Media models: `grok-imagine`, `grok-imagine-image-quality`, `grok-imagine-image`, `grok-imagine-image-2.0`, `grok-imagine-edit`, `grok-imagine-video`, and `grok-imagine-video-1.5`
- JSON image-edit and video-generation requests accept image references in `image`, `images`, `reference_images`, and `mask` objects. Use `url` for xAI-compatible payloads; the legacy `image_url` field remains accepted and is normalized to `url` before forwarding.
- Out of scope for this provider: TTS, transcription, browser automation, cookies, and Grok web scraping

### OAuth Configuration

The Grok OAuth flow uses PKCE and does not require committing private secrets. The default client details follow the public xAI OAuth flow used by compatible clients, and every value can be overridden by environment variable:

| Variable | Default |
|----------|---------|
| `XAI_OAUTH_CLIENT_ID` | Public xAI OAuth client ID |
| `XAI_OAUTH_SCOPE` | `openid profile email offline_access grok-cli:access api:access` |
| `XAI_OAUTH_REDIRECT_URI` | `http://127.0.0.1:56121/callback` |
| `XAI_OAUTH_AUTHORIZE_URL` | `https://auth.x.ai/oauth2/authorize` |
| `XAI_OAUTH_TOKEN_URL` | `https://auth.x.ai/oauth2/token` |
| `XAI_BASE_URL` | `https://api.x.ai/v1`; runtime-diagnostics override (account `base_url` controls request forwarding) |
| `XAI_GROK_CLI_VERSION` | `0.2.114`; optional override for the client identity sent to `cli-chat-proxy.grok.com`. The pinned value is also the floor: an override below it is dropped |

Administrators can create Grok OAuth or API-key accounts from the dashboard. OAuth authorization and reauthorization are also available through the admin API:

| Endpoint | Purpose |
|----------|---------|
| `POST /api/v1/admin/grok/oauth/auth-url` | Generate an xAI OAuth authorization URL |
| `POST /api/v1/admin/grok/oauth/exchange-code` | Exchange a callback URL, query string, or code for OAuth credentials |
| `POST /api/v1/admin/grok/oauth/refresh-token` | Validate or refresh a Grok refresh token |
| `POST /api/v1/admin/grok/accounts/:id/refresh` | Refresh an existing Grok account |

OAuth credential storage reuses the existing account JSON fields: `access_token`, `refresh_token`, `token_type`, `expires_at`, `base_url`, optional `email`, optional `subscription_tier`, and `entitlement_status`. OAuth inference defaults to `https://cli-chat-proxy.grok.com/v1`; existing OAuth accounts that stored the old `https://api.x.ai/v1` default are redirected to the subscription proxy at runtime. Explicit custom upstreams remain unchanged.

For API-key accounts, select **Grok → API Key** in the create-account dialog. The official base URL defaults to `https://api.x.ai/v1`; credentials use the existing `base_url` and `api_key` account fields. OAuth accounts continue to use the subscription flow above.

### Grok Build CLI Configuration

1. In the Sub2API admin dashboard, add either a `grok` OAuth account and complete xAI authorization, or add a Grok API-key account.
2. Create a Grok group, attach the account to it, then create a Sub2API API key assigned to that group.
3. In the user API-key page, click **Use Key** and select **Grok CLI**. The modal generates the correct file and base URL for macOS/Linux or Windows. It also provides an OpenCode configuration on the **OpenCode** tab.
4. If configuring manually, save the following as `~/.grok/config.toml` (Windows: `%USERPROFILE%\.grok\config.toml`):

```toml
[models]
default = "grok"
web_search = "grok"

[model."grok"]
model = "grok-4.5"
base_url = "https://your-sub2api.example.com/v1"
name = "Grok 4.5"
api_key = "sk-your-sub2api-key"
api_backend = "responses"
context_window = 1000000
supports_backend_search = true
```

Back up an existing `config.toml` before merging the entry. The file contains a Sub2API API key, so keep it private and restrict its permissions where supported. Verify the effective configuration and make a smoke request:

```bash
grok inspect
grok -p "Reply with sub2api-ok" -m grok
```

The `base_url` above is the public Sub2API URL ending in `/v1`, not `api.x.ai` or the internal xAI OAuth proxy URL.

### Usage And Quota Display

xAI quota is passive. Sub2API does not invent subscription quota values; it records whitelisted xAI rate-limit headers from successful or rate-limited upstream responses when xAI sends them. Before the first usable upstream response, the dashboard shows quota as unknown and still displays local Sub2API usage stats.

`401` responses temporarily remove accounts with invalid credentials from scheduling. `403` responses are treated as access or entitlement failures instead of token-refresh loops. `429` responses use `Retry-After` or a short cooldown to temporarily remove the account from scheduling.

New Grok image and video generation requests use a media-specific eligibility check. API-key accounts remain eligible. OAuth accounts with explicit Free or forbidden billing evidence are excluded from new media generation. Missing or malformed observations are probed before dispatch; a successful but incomplete billing response is treated as `billing_inconclusive` and remains eligible for backwards compatibility, because an unknown billing schema is not proof that the account lacks media entitlement. Operators can quarantine a known-bad account with `extra.grok_media_eligible=false` or force-enable a verified account with `true`. Imports run the billing-first quota probe proactively. Chat requests and video status lookups are not affected by this media-only quarantine. If no eligible account remains, the media endpoint returns HTTP `503` with error type `grok_media_no_eligible_account`.

Administrators can override automatic media eligibility through the account create/update API by setting `extra.grok_media_eligible` to `false` (exclude) or `true` (force eligible). On update, set it to `null` to remove the override and return to automatic probe-based behavior; omitting the field preserves the current override. A weekly allowance period alone is not treated as a paid tier signal. Successful image responses must contain at least one actual image output; empty HTTP `200` responses trigger account failover instead of being counted and returned as successful generations.

---

## TypeSafe / Jev Support

Sub2API supports TypeSafe and Ollama Cloud API-key accounts through the native, non-streaming System One protocol.

- Platforms: `typesafe` and `ollama_cloud`; account type: API Key
- Default upstream: `https://api.typesafe.ai` for TypeSafe; Ollama Cloud accounts use their configured Ollama Cloud upstream
- Public endpoint: `POST /v1/systemone`, the native System One protocol endpoint; it is not limited to a single model name
- Models: for TypeSafe accounts, public models are the keys of `credentials.model_mapping` (an empty mapping defaults to `jev-latest`, which `/v1/models` also returns for TypeSafe groups). This allows e.g. `jev-1.16.0` as a public model, or mapping `jev-latest` → `jev-1.16.0`.
- Ollama Cloud API-key accounts can also serve `/v1/systemone` for models declared via `model_mapping` keys or `extra.allowed_models` (for example the System One model `clef-2`).
- Models must be priceable (base, group, or channel pricing); unpriced models are rejected with HTTP `400` before any upstream call.
- Questions: `noul`, `choice`, and `score`

Requests and successful responses retain the native System One JSON structure. This endpoint is not compatible with Chat Completions, Responses, Anthropic Messages, or streaming clients.

Question validation follows the TypeSafe OpenAPI wire schema (also used by SDK v0.5.7). `instructions` may be omitted or `null` for all question types. Noul `criteria` may be omitted or `null`; its `true`/`false` descriptions and Choice descriptions accept strings, objects, arrays, or `null`. Score `criteria` must be a non-empty array of string, object, or array descriptions; a single level is valid. SDK integer-keyed Score maps are normalized to arrays by the SDK before sending.

```bash
curl https://your-sub2api.example.com/v1/systemone \
  -H 'Authorization: Bearer sk-your-sub2api-key' \
  -H 'Content-Type: application/json' \
  --data '{"model":"jev-latest","state":"Text to evaluate","questions":{"safety":{"type":"noul","instructions":"Evaluate whether the text is unsafe"}}}'
```

The built-in price for `jev-latest`, versioned `jev-*` IDs (for example `jev-1.16.0`, `jev-1.14.0`, `jev-1.13.0`), and the `jev-preview` alias is the standard `$0.042` per million input tokens, with `$0` for output tokens; Clef and Clef-2 are `$0.24` per million input tokens, with output free. Base (LiteLLM/fallback), group, or channel pricing can override these prices. Models without pricing on the billing resolution chain are rejected with HTTP `400` before any upstream call. Credential, billing, permission, rate-limit, overload, server, and network failures (`401`, `402`, `403`, `429`, `529`, `5xx`, transport errors) use the existing account error policy (including custom error codes and temporary-unschedulable rules) and fail over to another account; request errors (`400`, `413`, and `422`) are returned without retrying another account and never change account state. TypeSafe groups (and Composite requests routed to TypeSafe) reject Messages, Chat Completions, Responses, and count_tokens requests with `404`.

---

## Antigravity Support

Sub2API supports [Antigravity](https://antigravity.so/) accounts. After authorization, dedicated endpoints are available for Claude and Gemini models.

### Dedicated Endpoints

| Endpoint | Model |
|----------|-------|
| `/antigravity/v1/messages` | Claude models |
| `/antigravity/v1beta/` | Gemini models |

### Claude Code Configuration

```bash
export ANTHROPIC_BASE_URL="http://localhost:8080/antigravity"
export ANTHROPIC_AUTH_TOKEN="sk-xxx"
```

### Hybrid Scheduling Mode

Antigravity accounts support optional **hybrid scheduling**. When enabled, the general endpoints `/v1/messages` and `/v1beta/` will also route requests to Antigravity accounts.

> **⚠️ Warning**: Anthropic Claude and Antigravity Claude **cannot be mixed within the same conversation context**. Use groups to isolate them properly.

---

## Project Structure

```
sub2api/
├── backend/                  # Go backend service
│   ├── cmd/server/           # Application entry
│   ├── internal/             # Internal modules
│   │   ├── config/           # Configuration
│   │   ├── model/            # Data models
│   │   ├── service/          # Business logic
│   │   ├── handler/          # HTTP handlers
│   │   └── gateway/          # API gateway core
│   └── resources/            # Static resources
│
├── frontend/                 # Vue 3 frontend
│   └── src/
│       ├── api/              # API calls
│       ├── stores/           # State management
│       ├── views/            # Page components
│       └── components/       # Reusable components
│
└── deploy/                   # Deployment files
    ├── docker-compose.yml    # Docker Compose configuration
    ├── .env.example          # Environment variables for Docker Compose
    ├── config.example.yaml   # Full config file for binary deployment
    └── install.sh            # One-click installation script
```

## Star History

<a href="https://star-history.dera.page/#Wei-Shaw/sub2api&Date">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://star-history.dera.page/svg?repos=Wei-Shaw/sub2api&type=Date&theme=dark" />
   <source media="(prefers-color-scheme: light)" srcset="https://star-history.dera.page/svg?repos=Wei-Shaw/sub2api&type=Date" />
   <img alt="Star History Chart" src="https://star-history.dera.page/svg?repos=Wei-Shaw/sub2api&type=Date" />
 </picture>
</a>

---

## License

This project is licensed under the [GNU Lesser General Public License v3.0](LICENSE) (or later).

Copyright (c) 2026 Wesley Liddick

---

<div align="center">

**如果觉得有用，请给个 Star 支持一下！**

</div>
