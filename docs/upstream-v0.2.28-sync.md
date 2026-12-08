# 上游 v0.2.28 完整同步

目标 `Wei-Shaw/sub2api` v0.2.28，提交 `aa5d53fe81509314f371d53e3b3aa6495ac88b00`；范围从 v0.2.27 `4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5` 起。fork 固定生产基线 `230a906f0353fa82224a5359d9f2112d20c36a54`，版本 2.27.4。

166 条非 merge 提交按 first-parent 接纳顺序完整 cherry-pick -x；另补历史图片链路依赖 `7f2876def`，共 167 条来源提交。已覆盖的依赖升级保留空来源提交。完整 SHA 映射及 73 条 merge 清单见 [机器可读记录](upstream-v0.2.28-sources.json)。版本文件先引入 0.2.28，再单独恢复 fork 2.27.4；本任务不创建 Release。

## merge 独有改动核对

73 条 merge 中 56 条 remerge-diff 为空；17 条非空，不重复重放 merge 全量补丁。

- `29f6ae68a6`：模型诊断 time import 保留。
- `40fda7a702`、`a55ef06db7`、`02dea61bdb`：分配断言隔离由后续 leaf 的公共 subprocess helper 和 fork 原有独立进程覆盖；对应测试保留。
- `7aceae8025`：补 WS 同账号限额重试 helper 与回归；保留 fork 短 Retry-After 提示及长窗口抑制，合并中的旧重复用例删除不另重复执行。
- `8baebfee07`：保留 fork DOMPurify 3.5.1，未降级。
- `25af9b1dd2`：平台清单/provider profile、默认 adaptive 协议与 Ollama 测试入口整合；平台约束继续由应用清单校验，迁移采用 243 只扩展渠道监控约束；前端配额保留未知平台。
- `aefeef9b8e`：保留 fork Gemini 缓存、OAuth 声明隔离、用户/平台配额和实际出站计费；适配已有可选 quota 构造参数及 ProvideAdminService。
- `5d8acd11d8`：每次尝试的渠道计费字段并入 fork 用量结算；图片尺寸档位功能在 fork 不存在，不恢复已删除的独立路由。
- `ae9af756db`：保留 Cloudflare Anthropic URL、强制 Responses 探测跳过和对应用例。
- `753e4c1be8`：保留已提交响应后的粘性解绑及 fork 计费路径。
- `ceffff8dd1`：保留最终上游模型与计费模型候选。
- `e8e8557a25`：Wire、配额注入、协议分派、重复 model 安全改写与构造签名适配。
- `c6bf30817b`：统一出站 endpoint/model 与显式 reasoning 开关的判定和 CC 桥调用，保留对应源测试。
- `f9fba232a9`：已有 Kimi Coding K3.1 测试保留。
- `4e3b9b2e5f`：Gemini thought signature 补齐路径保留。
- `c13b088059`：Simple 模式分组隔离合并 fork Key 主组限制、quota/cyber 记录及表单闭合结构。

## fork 适配与限制

- 保留 292/harvest 身份、加密历史保护、OAuth RPM、请求级代理、备用出口、区域计费与请求级模型映射；断流熔断按账号和实际代理归因。
- DeepSeek 首事件规范化实现 `deepseek_chat_sse.go`、raw/桥接入口及回归文件保留。新增 Ollama reasoning 适配在现有 SSE 扫描路径中运行。
- 跨平台池按实际选中平台执行映射、配额与计费，同时保留 API Key 分组限制、用量缺失保护、图片保底费和缓存存储费。
- Gemini 新续链缓存采用租户隔离，保留 fork 工具选择验证与 SSE 错误信封；真实上游与生产未验证。
- EasyPay 和内置链上收款继续遵循 fork 的独立恢复期限；其他支付的已验签成功回调按上游恢复过期订单。
- gzip 主机白名单默认关闭；Codex 账号 zstd 默认关闭，与 fork 原压缩策略共存。压缩开关不授权重放已提交请求。
- 新提示：`ollama-cloud-platform-20261207`、`composite-cross-platform-pool-20261207`、`codex-request-zstd-20261207`；复用管理员/浏览器本地持久隐藏机制，公共 A→B→C 回归增加这三个 ID。

## 验证

完成来源记录、冲突内容、路径和 `git diff --check` 检查。首轮未运行本地全量验证；CI 失败后按范围运行了定向回归与前端类型检查，结果见下文。PR CI 是后端/前端及安全检查的执行入口，最终结果以 PR 当前 head 为准。Ollama 与 Codex 压缩 UI 已生成本地截图；浏览器工具鉴权限制导致附件尚未上传。真实供应商、生产数据库升级和部署尚未验证；本文不宣称线上生效。

## CI 整合修复（2026-12-08）

production 继续前进到 `739d9f24bc215524a735310860b5fa86a081ea64`，已通过 merge 纳入原 PR，保留付款复核和 TLA 状态机修复。首轮 CI 暴露的分组/定价/调度签名、缺失 import、重复 fixture 与模式表单已修复。Ollama 创建/编辑 10 个定向用例和前端 vue-tsc 已通过；service 包可编译，平台桶数量断言改为统一目录的完整集合。

分配断言还依赖上游历史 `6c140b897` / `957a83f32` 的 `openai_responses_orphan_precheck.go`，已按 v0.2.28 最终实现补齐并用于现有兼容入口；保留现有粗筛工具函数供其独立回归使用。该文件补齐计入 fix，不另冒充完整重放历史性能 PR。


production 随后前进到 `166e11b2f9734d708f33b25025246da5dc009992`，本 PR 已合入 OAuth 绑定代理修复、跨账号借票链路移除与 fork 2.27.5 版本更新；保留本账号 292 ticket 路径及 DeepSeek 首事件规范化，未恢复 production 已删除的借票功能。

按维护者要求删除 133 份过时/重复 CI 入口，新增合并的当前候选协议回归，工作流从 143 份降为 11 份。完整 Go 单元/集成、全量前端 Vitest、lint、安全、多节点、支付与运行时验收继续执行；删除清单及覆盖归属见 `.github/ci/README.md`。最终 PR head 的持续验证仍以 GitHub checks 为准，不用历史对照成功代替当前候选。

## Gemini 组合池续链兼容

新写入的 Gemini Responses 状态同时保存用户、API Key 和原账号。组合池状态额外标记严格 API Key 归属；原生 Gemini 入口保留同一用户跨 Key 续链的已有行为。组合池第二轮先读取属于当前调用者的状态，再固定到原 Gemini 账号；优先级、粘性会话或重试不得把历史转给其他账号。原账号不可调度或不在当前候选范围时拒绝，状态缓存故障返回 503，不通过放大候选池兜底。普通 OpenAI 续链继续使用原归属检查。

升级前不含账号归属的 Gemini 缓存仍可用于原生 Gemini 入口，但不能授权新的组合池续链；客户端需发送完整历史创建新会话。没有数据库迁移，缓存沿用原 TTL；代码回滚会恢复原组合池第二轮拒绝行为。真实路由回归覆盖两轮请求、优先级变化、同用户更换 API Key、原账号停调与零跨账号发送。
