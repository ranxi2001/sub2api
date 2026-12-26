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

<tr>
<td width="180"><a href="https://veilx.io/#/hello/SJRBRVDV"><img src="assets/partners/logos/veilx.png" alt="veilx" width="150"></a></td>
<td>Thanks to Veilx for sponsoring this project! <a href="https://veilx.io/#/hello/SJRBRVDV">Veilx</a> CDN is purpose-built for large-scale AI API traffic, deeply optimized for relay services and call chains across OpenAI, Claude, Gemini, and scenarios like chat, image generation, embeddings, and streaming — delivering lower latency and higher stability under heavy concurrency. It also offers China three-network optimized return lines, making it ideal for global AI relay platforms, overseas AI SaaS, and cross-border high-concurrency deployments.
</td>
</tr>

<tr>
<td width="180"><a href="https://roxybrowser.com/invite/bgGKG7"><img src="assets/partners/logos/RoxyBrowser.png" alt="veilx" width="150"></a></td>
<td>Thanks to RoxyBrowser for sponsoring this project! <a href="https://roxybrowser.com/invite/bgGKG7">RoxyBrowser</a> RoxyBrowser is the perfect partner for Sub2API: it features a built-in native Roxy AI Agent and high-quality native residential IPs, supports batch automation via simple commands, and significantly boosts security and efficiency for multi-account management! Click <a href="https://roxybrowser.com/invite/bgGKG7">this link</a> to sign up and receive a free residential IP package plus a 10% lifetime discount.
</td>
</tr>

<tr>
<td width="180"><a href="https://nagora.ai/"><img src="assets/partners/logos/nagora.png" alt="Nagora" width="150"></a></td>
<td><a href="https://nagora.ai/">Nagora</a> is a multi-model AI API gateway built for developers and teams. With a single account and API key, you can access more than 26 leading text and image models through one unified interface. It is compatible with OpenAI, Anthropic, and Gemini protocols and integrates seamlessly with development tools such as Claude Code, Codex, and Gemini CLI. The platform provides intelligent routing, automatic failover, transparent pricing, and consolidated billing, along with budget management, rate limiting, and concurrency controls. This makes AI usage more reliable and manageable across individual development, team collaboration, and production environments. No changes to your existing application are required. Simply replace the Base URL and API key to complete the integration in as little as one minute.</td>
</tr>

<tr>
<td width="180"><a href="https://s.qiniu.com/u6rQrq"><img src="assets/partners/logos/qiniu.jpg" alt="Qiniu AI" width="150"></a></td>
<td>Thanks to Qiniu AI for sponsoring this project! Qiniu AI is the enterprise-grade large-model MaaS platform under Qiniu Cloud (02567.HK), offering one-stop access to 150+ mainstream models worldwide, compatible with the protocols of major global model providers, and covering full-modality capabilities including text, image, audio, video, and file processing, serving over 1.69 million enterprises and developers. Qiniu AI offers an exclusive benefit for Sub2API users: register via <a href="https://s.qiniu.com/u6rQrq">this link</a> — enterprise users get 12 million tokens free, and developers get 3 million tokens free.</td>
</tr>

<tr>
<td width="180"><a href="https://api.fenno.ai/s/dC4k"><img src="assets/partners/logos/fennoai.jpg" alt="FennoAI" width="150"></a></td>
<td>Thanks to FennoAI for sponsoring this project! FennoAI is a high-stability, high-performance API relay provider for enterprise R&D teams and developers, compatible with the OpenAI and Anthropic protocols and seamlessly integrating with mainstream AI coding tools such as Codex, Claude Code, and OpenCode. The platform delivers enterprise-grade stability, supporting call volumes of 100 billion tokens per day, and supports business-to-business settlement and invoicing for both domestic and overseas entities to meet enterprise R&D and procurement needs. As an exclusive benefit for Sub2API users, purchase a subscription via the <a href="https://api.fenno.ai/s/dC4k">exclusive link</a> to get $50 worth of Coding Plan credit for only $1.99. Referral rewards are also available: invite friends to purchase and earn up to 20% commission — the more you invite, the more you earn.</td>
</tr>

<tr>
<td width="180"><a href="https://www.rapidproxy.io/?ref=sub2api"><img src="assets/partners/logos/rapidproxy.jpg" alt="RapidProxy" width="150"></a></td>
<td><a href="https://www.rapidproxy.io/?ref=sub2api">RapidProxy</a> is a data collection proxy solution built for developers, providing stable and reliable residential proxy services. With 90M+ global residential IPs and 200+ country coverage, intelligent rotation, and precise geo-targeting, it helps projects such as web scraping, AI data training, SEO monitoring, and e-commerce data analysis break through access restrictions and improve data collection efficiency. It supports mainstream automation frameworks such as Playwright, Selenium, and Puppeteer, with prices as low as $0.65/GB — <a href="https://www.rapidproxy.io/?ref=sub2api">start your free test now</a>.</td>
</tr>

<tr>
<td width="180"><a href="https://hao.ai"><img src="assets/partners/logos/haoai.png" alt="hao.ai" width="150"></a></td>
<td><a href="https://hao.ai">hao.ai</a> is a high-speed, stable unified large-model API gateway for developers and teams. With a single API Key and a unified interface, you can access mainstream models such as GPT, Claude, and xAI Grok, with compatibility for common protocols and SDKs including OpenAI and Anthropic. The platform provides model routing, failover, team management, and complete request logs, with model prices as low as 15% of official reference pricing, helping users build AI applications more simply, more reliably, and at lower cost.</td>
</tr>

<tr>
<td width="180"><a href="https://www.swiftproxy.net/?ref=sub2api"><img src="assets/partners/logos/swiftprox.png" alt="Swiftproxy" width="150"></a></td>
<td>Swiftproxy is a high-performance proxy solution built for developers, providing stable and reliable residential and static residential proxy services. With 90M+ clean residential IPs, global coverage, flexible rotation, and precise geo-targeting, it helps projects such as web scraping, AI automation, browser automation, SEO monitoring, and multi-account management overcome access restrictions and improve workflow efficiency. It supports HTTP(S) and SOCKS5 protocols, integrates with popular automation tools like Playwright, Selenium, and Puppeteer, with dynamic proxy traffic that never expires until used and free testing available — <a href="https://www.swiftproxy.net/?ref=sub2api">start your free test now</a>!</td>
</tr>

<tr>
<td width="180"><a href="https://www.axisnow.io/zh/docs/guide/sub2api"><img src="assets/partners/logos/axisnow.jpg" alt="AxisNow" width="150"></a></td>
<td>Protect and accelerate your Sub2API with AxisNow<br>Optimized routes for users in mainland China, WAF and rate limiting to protect your API entry point, and support for self-hosted or subscription CDN edge nodes. <a href="https://www.axisnow.io/zh/docs/guide/sub2api">View the Sub2API integration guide →</a></td>
</tr>

<tr>
<td width="180"><a href="https://pp.dog/register?aff=SUB2API"><img src="assets/partners/logos/ppdog.png" alt="PP.dog" width="150"></a></td>
<td><a href="https://pp.dog/register?aff=SUB2API">PP.dog</a> is a source-level API gateway with its own massive account pool, purpose-built as an upstream relay for downstream transit stations and high-frequency developers — saving you the hassle of building and maintaining your own account pool. ✅ Direct from source: self-operated account pool with no middleman markup; 🧧 Cost crusher: combined rate multiplier as low as 0.03x, just 0.35% of official pricing; 🚀 Blazing fast: first-token latency < 1s, on par with the official native API. <a href="https://www.pp.dog/register?aff=SUB2API">Get started with PP.dog now</a></td>
</tr>

<tr>
<td width="180"><a href="https://colaproxy.com/?utm_source=sub2api&utm_medium=sub2api&ref=sub2api"><img src="assets/partners/logos/cola-proxy.jpg" alt="ColaProxy" width="150"></a></td>
<td>ColaProxy provides high-quality residential proxies built for web scraping, automation, and multi-account management. Get a free trial with non-expiring traffic, pricing starting as low as $0.3/GB, unlimited concurrent connections, and intelligent IP rotation for a smoother, more stable proxy experience. Use discount code COLA10 to get 10% off and start scaling your projects with reliable residential proxies today. <a href="https://colaproxy.com/?utm_source=sub2api&utm_medium=sub2api&ref=sub2api">Get started with ColaProxy</a></td>
</tr>

<tr>
<td width="180"><a href="https://x.com/chenju_ai"><img src="assets/partners/logos/chenju_ai.png" alt="Chenju" width="150"></a></td>
<td>Thanks to <a href="https://x.com/chenju_ai">Chenju</a> for sponsoring this project! This is probably the only ad slot in this section that doesn't ask you to sign up for anything. Good open-source projects deserve to be paid for, so Chenju is chipping in a gift and raising a glass to the author. Find <a href="https://x.com/chenju_ai">Chenju</a> on X to chat about API relays, upstream providers, or just shoot the breeze.</td>
</tr>

<tr>
<td width="180"><a href="https://t.me/AACC8888888"><img src="assets/partners/logos/ooko.ai.png" alt="ooko.ai" width="150"></a></td>
<td>🔑 Buying AI accounts at top prices | Gemini · Claude · GPT | Main and alt accounts all welcome, any channel wanted | Pay-per-usage supported | Seeking first-hand resources from major providers, I'll bring the KEY.<br>WeChat: Liuyou-zawd | Telegram: <a href="https://t.me/AACC8888888">AACC8888888</a></td>
</tr>

<tr>
<td width="180"><a href="https://soleapi.com/r/sub2api"><img src="assets/partners/logos/soleapi.png" alt="SoleAPI" width="150"></a></td>
<td>Thanks to <a href="https://soleapi.com/r/sub2api">SoleAPI</a> for supporting this project! SoleAPI is an AI model gateway for developers and enterprises: one API key gives you access to 30+ leading models including Claude, GPT and Gemini. It is natively compatible with the OpenAI and Anthropic protocols, so Claude Code, Codex, Cursor and your existing SDKs work by simply changing the Base URL. Requests are routed in real time by latency and upstream health, with millisecond-level automatic failover to backup channels, 99.99% service availability and 24/7 technical support. Every call lands on a single bill with per-request token and cost breakdowns you can inspect at any time. Sign up through this project's <a href="https://soleapi.com/r/sub2api">referral link</a> to receive free trial credits, and earn ongoing cashback by inviting friends who top up!</td>
</tr>

<tr>
<td width="180"><a href="https://api.muteki.site/register?aff=Sub2"><img src="assets/partners/logos/marucode.jpg" alt="MaruCode" width="150"></a></td>
<td><a href="https://api.muteki.site/register?aff=Sub2">MaruCode</a> — a small, no-frills API site that does a bit of charity now and then. 🍟 Every Thursday it runs limited-time rate-multiplier events. In operation for over half a year, with a 3K-member main group, focused on stability and welcoming collaboration with universities, enterprises, and more — thank you 🙇. It runs a self-operated account pool with no top-up marketing gimmicks, mainly offering mainstream models such as Codex (GPT 6.2 Astra), Claude Code (Claude Opus 5.5), and GPT Image 2.6, with WebSocket protocol support, clearly published pricing (Codex 0.3x, CC 1.7x), and a transparent exchange rate (1:1).</td>
</tr>

<tr>
<td width="180"><a href="https://massivetokens.com/signup?ref=SUB2API"><img src="assets/partners/logos/massivetokens.jpg" alt="Massive Tokens" width="150"></a></td>
<td><a href="https://massivetokens.com/signup?ref=SUB2API">Massive Tokens</a> supplies Claude API access at wholesale per-token prices to businesses and high-volume developers. It serves the standard Anthropic Messages API, so it works with Claude Code, Sub2API, LiteLLM and One API without code changes. Sign up with code SUB2API for 5% off every call, then join our Telegram group @massivetokens (<a href="https://t.me/massivetokens">https://t.me/massivetokens</a>) and ask an admin for $10 in credits.</td>
</tr>

<tr>
<td width="180"><a href="https://www.dataeyes.vip/?promoter_code=9dkfv2r3"><img src="assets/partners/logos/DataEyesAI.png" alt="DataEyesAI" width="150"></a></td>
<td><a href="https://www.dataeyes.vip/?promoter_code=9dkfv2r3">DataEyesAI</a> is an all-in-one AI API platform for developers and businesses, offering unified access to leading models including OpenAI, Claude, and Gemini for AI coding and text, image, audio, and video generation. It supports popular AI coding tools such as Claude Code and Codex, with pay-as-you-go pricing, real-time usage and cost monitoring, and 24/7 technical support to simplify model integration and keep development costs under control. New users can sign up through <a href="https://www.dataeyes.vip/?promoter_code=9dkfv2r3">this link</a> to claim usage credits. From coding to multimodal creation, start your AI journey in one place!</td>
</tr>

<tr>
<td width="180"><a href="https://flewip.com/?utm_source=sub2api&utm_medium=referral&utm_campaign=sub2api"><img src="assets/partners/logos/flewip.jpg" alt="FlewIP" width="150"></a></td>
<td><a href="https://flewip.com/?utm_source=sub2api&utm_medium=referral&utm_campaign=sub2api">FlewIP</a> provides reliable global proxy solutions for developers, businesses, and data-driven projects. With residential and static ISP proxies covering 190+ countries, flexible rotating and sticky sessions, and HTTP(S)/SOCKS5 support, FlewIP helps power web scraping, AI workflows, automation, SEO monitoring, and e-commerce research. Residential proxies start at just $0.18/GB, while US static ISP proxies are available from $2/IP/month. Non-expiring residential traffic and flexible unlimited bandwidth plans make it easier to scale your operations. <a href="https://flewip.com/?utm_source=sub2api&utm_medium=referral&utm_campaign=sub2api">Start your free trial today</a> and explore FlewIP's global proxy network.</td>
</tr>

<tr>
<td width="180"><a href="https://modelflare.dev/sign-up?utm_source=github&utm_campaign=sub2api"><img src="assets/partners/logos/modelflare.png" alt="Modelflare" width="150"></a></td>
<td>Modelflare: Full strength, stable, nothing watered down. Global SOTA models at a lower cost. Operated by US-based Havenbyte LLC, Modelflare supports GPT, Claude, Gemini, Grok, and other leading models through common compatible protocols, plus 40+ image and video models. Cache compensation is a highlight: selected OpenAI groups (price-first, stable, and premium) guarantee daily cache hit rates of 65%, 75%, or 85%, and if eligible requests fall short, Modelflare refunds the difference, visible on the usage dashboard after settlement. Special offers: a single top-up of US$20 unlocks the GPT discount group at a 0.015x price multiplier, and a single top-up of US$50 unlocks the Claude discount group at a 0.03x multiplier. Register via <a href="https://modelflare.dev/sign-up?utm_source=github&utm_campaign=sub2api">this exclusive link</a> to get started.</td>
</tr>

<tr>
<td width="180"><a href="https://modelgo.ai/?utm_source=sub2api&utm_medium=sponsorship&utm_content=readme&campaign_id=sub2api&ad_group_id=readme"><picture><source media="(prefers-color-scheme: dark)" srcset="assets/partners/logos/modelgo-dark.svg"><img src="assets/partners/logos/modelgo.svg" alt="ModelGo" width="150"></picture></a></td>
<td><a href="https://modelgo.ai/?utm_source=sub2api&utm_medium=sponsorship&utm_content=readme&campaign_id=sub2api&ad_group_id=readme">ModelGo</a> is an all-in-one AI model aggregation platform. With a single API key, you can access popular models like Claude, GPT, Gemini, and DeepSeek, along with the latest multimodal models for image, audio, and video generation. Fully compatible with both OpenAI and Anthropic APIs, ModelGo integrates seamlessly with tools like Claude Code, Codex, and Cursor. It offers 99.99% uptime and 24/7 technical support. Track costs for every API call, monitor usage through visual dashboards, and manage budgets and spending limits. 🎁 Sign up to get 50% off the latest DeepSeek V4.1 Flash 1214 model, plus up to $25 in bonus credits on your first top-up!</td>
</tr>

<tr>
<td width="180"><a href="https://apione.ai/?source=sub2api"><img src="assets/partners/logos/apione.png" alt="APIONE" width="150"></a></td>
<td>Thanks to <a href="https://apione.ai/?source=sub2api">APIONE</a> for sponsoring this project! Still frustrated by model dilution, prompt injection, and unstable upstreams? APIONE is committed to zero dilution and zero injection, supporting mainstream models such as Claude, GPT, and Gemini, and compatible with AI coding tools like Claude Code and Codex. API relay platforms are welcome to integrate APIONE as their upstream, with exclusive reseller pricing and even better discounts for high volume!</td>
</tr>

</table>

二维码长期有效。需要长期留档、报告问题或讨论具体改动时，请使用 [Issues](https://github.com/ranxi2001/sub2api/issues)。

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

感谢向本 fork 提交并合入 PR 的贡献者。以下名单截至 **2026-12-24**，按本仓库 **1,143 个已合并 PR** 的作者统计，共 **53 位**；按已合并 PR 数量降序排列，同数时按 GitHub 用户名排序（忽略大小写）。头像提示包含对应数量，后续贡献以 [GitHub 已合并 PR](https://github.com/ranxi2001/sub2api/pulls?q=is%3Apr+is%3Amerged) 为准。

<p>
  <a href="https://github.com/ranxi2001"><img src="https://avatars.githubusercontent.com/u/77790009?v=4" width="56" height="56" alt="Onefly" title="ranxi2001 · 805 个已合并 PR" /></a>
  <a href="https://github.com/akihitohyh"><img src="https://avatars.githubusercontent.com/u/79531840?v=4" width="56" height="56" alt="akihitohyh" title="akihitohyh · 90 个已合并 PR" /></a>
  <a href="https://github.com/seanshigit"><img src="https://avatars.githubusercontent.com/u/275431760?v=4" width="56" height="56" alt="seanshigit" title="seanshigit · 39 个已合并 PR" /></a>
  <a href="https://github.com/ambi-vip"><img src="https://avatars.githubusercontent.com/u/46626203?v=4" width="56" height="56" alt="ambi-vip" title="ambi-vip · 24 个已合并 PR" /></a>
  <a href="https://github.com/blackdm666"><img src="https://avatars.githubusercontent.com/u/67053678?v=4" width="56" height="56" alt="老黑" title="blackdm666 · 24 个已合并 PR" /></a>
  <a href="https://github.com/Yukino-Akane"><img src="https://avatars.githubusercontent.com/u/264339178?v=4" width="56" height="56" alt="Yukino-Akane" title="Yukino-Akane · 16 个已合并 PR" /></a>
  <a href="https://github.com/Keegan920"><img src="https://avatars.githubusercontent.com/u/142722862?v=4" width="56" height="56" alt="Keegan920" title="Keegan920 · 13 个已合并 PR" /></a>
  <a href="https://github.com/QQQHHHDDD"><img src="https://avatars.githubusercontent.com/u/51820811?v=4" width="56" height="56" alt="QQQHHHDDD" title="QQQHHHDDD · 11 个已合并 PR" /></a>
  <a href="https://github.com/shirosoralumie648"><img src="https://avatars.githubusercontent.com/u/92046446?v=4" width="56" height="56" alt="shirosoralumie648" title="shirosoralumie648 · 10 个已合并 PR" /></a>
  <a href="https://github.com/akayedi"><img src="https://avatars.githubusercontent.com/u/90334896?v=4" width="56" height="56" alt="akayedi" title="akayedi · 9 个已合并 PR" /></a>
  <a href="https://github.com/ArnonEnbar"><img src="https://avatars.githubusercontent.com/u/283584785?v=4" width="56" height="56" alt="ArnonEnbar" title="ArnonEnbar · 9 个已合并 PR" /></a>
  <a href="https://github.com/Entropy-Enthalpy"><img src="https://avatars.githubusercontent.com/u/55441397?v=4" width="56" height="56" alt="Entropy-Enthalpy" title="Entropy-Enthalpy · 7 个已合并 PR" /></a>
  <a href="https://github.com/psyche314"><img src="https://avatars.githubusercontent.com/u/180074435?v=4" width="56" height="56" alt="psyche314" title="psyche314 · 7 个已合并 PR" /></a>
  <a href="https://github.com/spake404"><img src="https://avatars.githubusercontent.com/u/123435269?v=4" width="56" height="56" alt="spake404" title="spake404 · 7 个已合并 PR" /></a>
  <a href="https://github.com/danvilig"><img src="https://avatars.githubusercontent.com/u/230506945?v=4" width="56" height="56" alt="danvilig" title="danvilig · 6 个已合并 PR" /></a>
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
  <a href="https://github.com/hugo666-code"><img src="https://avatars.githubusercontent.com/u/58542475?v=4" width="56" height="56" alt="hugo666-code" title="hugo666-code · 2 个已合并 PR" /></a>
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
  <a href="https://github.com/nox18"><img src="https://avatars.githubusercontent.com/u/236129688?v=4" width="56" height="56" alt="nox18" title="nox18 · 1 个已合并 PR" /></a>
  <a href="https://github.com/qfkj99"><img src="https://avatars.githubusercontent.com/u/54947503?v=4" width="56" height="56" alt="qfkj99" title="qfkj99 · 1 个已合并 PR" /></a>
  <a href="https://github.com/sylarchen1389"><img src="https://avatars.githubusercontent.com/u/43306063?v=4" width="56" height="56" alt="sylarchen1389" title="sylarchen1389 · 1 个已合并 PR" /></a>
  <a href="https://github.com/Terry1321"><img src="https://avatars.githubusercontent.com/u/41000037?v=4" width="56" height="56" alt="Terry1321" title="Terry1321 · 1 个已合并 PR" /></a>
  <a href="https://github.com/Undertone0809"><img src="https://avatars.githubusercontent.com/u/72488598?v=4" width="56" height="56" alt="Undertone0809" title="Undertone0809 · 1 个已合并 PR" /></a>
  <a href="https://github.com/wangbuliuxing714"><img src="https://avatars.githubusercontent.com/u/190070575?v=4" width="56" height="56" alt="wangbuliuxing714" title="wangbuliuxing714 · 1 个已合并 PR" /></a>
  <a href="https://github.com/XueHua-s"><img src="https://avatars.githubusercontent.com/u/97370135?v=4" width="56" height="56" alt="XueHua-s" title="XueHua-s · 1 个已合并 PR" /></a>
  <a href="https://github.com/yuanyuan19"><img src="https://avatars.githubusercontent.com/u/120552623?v=4" width="56" height="56" alt="yuanyuan19" title="yuanyuan19 · 1 个已合并 PR" /></a>
  <a href="https://github.com/zhoumooooo"><img src="https://avatars.githubusercontent.com/u/271002711?v=4" width="56" height="56" alt="zhoumooooo" title="zhoumooooo · 1 个已合并 PR" /></a>
  <a href="https://github.com/zlr930"><img src="https://avatars.githubusercontent.com/u/161594276?v=4" width="56" height="56" alt="zlr930" title="zlr930 · 1 个已合并 PR" /></a>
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

## TypeSafe / Jev 使用说明

Sub2API 支持使用 TypeSafe 与 Ollama Cloud API Key 账户，通过原生、非流式的 System One 协议调用模型。

- 平台：`typesafe` 与 `ollama_cloud`；账号类型：API Key
- 默认上游：TypeSafe 为 `https://api.typesafe.ai`；Ollama Cloud 账号使用其配置的 Ollama Cloud 上游地址
- 对外端点：`POST /v1/systemone`，System One 原生协议端点，不再限定单一模型名
- 模型：TypeSafe 账号的公开模型来自 `credentials.model_mapping` 的键（映射为空时默认 `jev-latest`，TypeSafe 分组的 `/v1/models` 也会返回该模型）。因此可以把 `jev-1.16.0` 作为公开模型，或配置 `jev-latest` → `jev-1.16.0` 的映射。
- Ollama Cloud API Key 账号也可通过 `/v1/systemone` 提供由 `model_mapping` 的键或 `extra.allowed_models` 声明的模型（例如 System One 模型 `clef-2`）。
- 模型必须可计价（基础价、分组价或渠道价），无定价的模型会在任何上游请求前以 HTTP `400` 拒绝。
- 问题类型：`noul`、`choice`、`score`

请求和成功响应保持 System One 原生 JSON 结构。该端点不兼容 Chat Completions、Responses、Anthropic Messages 或流式客户端。

问题校验遵循 TypeSafe OpenAPI 的线上协议 schema（SDK v0.5.7 也使用该 schema）。所有问题的 `instructions` 都可以省略或为 `null`。Noul 的 `criteria` 可以省略或为 `null`，其中 `true`/`false` 的描述和 Choice 描述支持字符串、对象、数组或 `null`。Score 的 `criteria` 必须是至少包含一档描述的数组，每档支持字符串、对象或数组；单档也合法。SDK 的整数键 Score 映射会由 SDK 在发送前转换为数组。

```bash
curl https://your-sub2api.example.com/v1/systemone \
  -H 'Authorization: Bearer sk-your-sub2api-key' \
  -H 'Content-Type: application/json' \
  --data '{"model":"jev-latest","state":"待评估文本","questions":{"safety":{"type":"noul","instructions":"评估文本是否不安全"}}}'
```

`jev-latest`、带版本的 `jev-*`（如 `jev-1.16.0`、`jev-1.14.0`、`jev-1.13.0`）与 `jev-preview` 别名的内置标准价为输入 `$0.042/百万 tokens`、输出 `$0`；Clef 与 Clef-2 为输入 `$0.24/百万 tokens`、输出免费。基础价（LiteLLM/内置回退）、分组价或渠道价均可覆盖。计费解析链上无定价的模型会在任何上游请求前以 HTTP `400` 拒绝。凭据、欠费、权限、限流、过载、服务端和网络错误（`401`、`402`、`403`、`429`、`529`、`5xx`、传输错误）沿用现有账号错误策略（含自定义错误码与临时不可调度规则）并切换账号；请求错误（`400`、`413`、`422`）不会切换账号重试，也不会改变账号状态。TypeSafe 分组（以及路由到 TypeSafe 的 Composite 请求）调用 Messages、Chat Completions、Responses、count_tokens 时返回 `404`。

---

## 许可证

本项目基于 [GNU 宽通用公共许可证 v3.0](LICENSE)（或更高版本）授权。

Copyright (c) 2026 Wesley Liddick

---

<div align="center">

**如果觉得有用，请给个 Star 支持一下！**

</div>
