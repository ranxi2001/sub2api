# AGENTS.md — 结构与设计规范

本文件约束本仓库的**代码结构与设计纪律**，适用于所有贡献者以及参与开发的 AI 编码 Agent（Codex、Claude 等）。贡献流程、Agent 使用披露要求见 [CONTRIBUTING.md](CONTRIBUTING.md)；PR 正文按 `.github/PULL_REQUEST_TEMPLATE.md` 逐节填写。Review 时按本规范核查，不符合的改动会被要求调整。

## 一、文件规模：大文件只减不增

- 手写文件以 **2000 行**为警戒线。超过警戒线的文件，PR 原则上只能减少或持平其行数；确需净增的，必须在 PR 正文说明理由（为什么不能拆新文件）。
- **新功能默认新建文件**，按域命名、一个文件一个域（如 `xxx_service.go` 只承载一个业务域）。禁止把新逻辑顺手塞进「最近打开的那个大文件」。
- 生成代码豁免本节：`backend/ent/`、`wire_gen.go`、协议生成文件等不要手工编辑，更不要手工拆分。
- 已知存量大文件（如 `account_test_service.go`、`openai_gateway_handler.go`、`SettingsView.vue`）的拆分欢迎单独提 PR，但不要与功能改动混在同一个 PR 里。

## 二、后端分层

- `handler`：协议适配与参数校验，不写业务规则、不直查数据库。
- `service`：业务规则与编排。
- `repository`：数据访问，不写业务判断。
- 跨域复用走已有 service 接口，禁止复制粘贴同一逻辑到多个文件。
- 单个函数超过约 150 行时优先拆分；拆分保持行为不变、测试覆盖不下降。

## 三、前端原子化

- 组件按三层归位：基础控件 `components/ui`（无业务语义）→ 业务组件 `components/<域>`（承载一个业务概念）→ 视图 `views`（只做页面编排）。
- 视图里的业务逻辑抽到 `composables/`，不要在视图文件中堆状态机与数据拼装。
- 巨型视图（如 `SettingsView.vue`、`GroupsView.vue`）新增功能区块时，默认拆为子组件文件，不要继续在原文件里追加整段模板与逻辑。

## 四、上游同步友好

本仓库是上游的 fork，周期性 cherry-pick 上游版本。改动上游继承文件时：

- 保持改动局部、最小化触碰面；fork 特有功能优先用**独立文件**承载，而不是散布进上游大文件。
- 功能改动与 fork 适配改动分开提交，提交信息写清为什么。
- 大规模重构上游骨架文件前先开 Issue 讨论：拆分收益要与后续同步上游的冲突成本一起评估。

## 五、硬门禁（CI 会卡，提交前先自查）

- 新增管理员路由必须登记 `backend/internal/server/routes/testdata/admin-route-policy.tsv`。
- DTO/响应结构变更必须同步 `backend/internal/server/api_contract_test.go` 的 golden 期望。
- 数据库迁移按现有最大编号顺延、文件名全局唯一；编号冲突时后到者改号。
- 新增管理员可见功能必须登记 `frontend/src/constants/newFeatureNotices.ts` 的 notice ID 并接入 `NewFeatureBadge`。
- 后端单元测试使用 `-tags=unit`；提交前 `gofmt` 与 `git diff --check` 须干净。

## 六、Agent 特别条款

- 开工前先读本文件与 CONTRIBUTING.md；不确定新代码该放哪一层时，先拆新文件，不要往大文件里塞。
- 不顺手重构无关代码；发现结构问题先记录到 PR 描述或 Issue，不要扩大当前改动范围。
- 交付时在 PR 正文的自查一节逐项对照本文件确认；未运行的检查如实标注，不把「应该没问题」写成已验证。
