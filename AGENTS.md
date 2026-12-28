# AGENTS.md — 结构与设计规范

本文件约束本仓库的**代码结构与设计纪律**，适用于所有贡献者以及参与开发的 AI 编码 Agent（Codex、Claude 等）。贡献流程、Agent 使用披露要求见 [CONTRIBUTING.md](CONTRIBUTING.md)；PR 正文按 `.github/PULL_REQUEST_TEMPLATE.md` 逐节填写。Review 时按本规范核查，不符合的改动会被要求调整。

## 一、文件规模：大文件只减不增

- 手写文件以 **2000 行**为警戒线。超过警戒线的文件，PR 原则上只能减少或持平其行数；确需净增的，必须在 PR 正文说明理由（为什么不能拆新文件）。
- **新功能默认新建文件**，按域命名、一个文件一个域（如 `xxx_service.go` 只承载一个业务域）。禁止把新逻辑顺手塞进「最近打开的那个大文件」。
- 生成代码豁免本节：`backend/ent/`、`wire_gen.go`、协议生成文件等不要手工编辑，更不要手工拆分。
- 已知存量大文件（如 `account_test_service.go`、`openai_gateway_handler.go`、`SettingsView.vue`）的拆分欢迎单独提 PR，但不要与功能改动混在同一个 PR 里。
- **深模块优先（Ousterhout Deep Modules）**：用 `1–3` 个窄接口隐藏协议解析、边界钳制、默认值与错误映射等内部复杂度；按**业务域/协议知识内聚**组织文件，禁止按执行时序（`parse` → `process` → `write`）拆成共享内部格式的浅层透传文件。注释聚焦不变量与「为什么」，不复述代码字面逻辑。
- **新建与演进文件的四阶段渐进式标尺**（防止新文件长成下一个 2000 行巨石，同时避免过度碎片化；不可变迁移 `backend/migrations/`、锁文件与第三方代码 `backend/third_party/` 同属豁免）：
  1. **Green（内聚甜点区与反碎片化下限）**：Go 业务 `120–300 行`、TS 领域/API `100–280 行`、Vue 组件 `80–220 行`、测试 `150–350 行`。非平凡模块保持 `>= 100–120 行` 下限（仅边界适配器或独立入口可 `< 100 行`），禁止把完整概念打碎成多个 `50 行` 透传小文件。
  2. **Amber（自然演进观察区）**：Go `300–400 行`、TS `280–360 行`、Vue `220–280 行`、测试 `350–450 行`。允许单一概念自然生长，不强制硬拆，但停止合入无关职责并提前识别信息隐藏边界。
  3. **Red（新建与增长拆分上限）**：Go **`500 行`**、TS **`450 行`**、Vue **`350 行`**、测试 **`600 行`**（控制在 Agent 单次 `800 行` 读取窗口内）。触及上限前按信息隐藏接缝拆为同包未导出兄弟文件（Vue 抽至 `composables/` 或纯 `.ts` 领域模块）；测试文件超限时优先将重复过程式代码压缩为表驱动边界矩阵；禁止在单一状态机/算法中途硬切 `part1`/`part2`。
  4. **Legacy Ratchet（存量大文件渐进收敛）**：`500–2000 行` 存量文件在 `fix`/`feat` PR 中同样遵循零膨胀——新业务逻辑 `100%` 抽入新建内聚兄弟文件（`120–250 行`），原文件仅保留 `<= 10–15 行` 窄调用钩子；`> 2000 行` 警戒线文件严格执行上文「只减不增，确需最小钩子净增须在 PR 正文说明理由」。存量拆分仅针对高频改动痛点，按**单一子域（`150–300 行`）**提独立零行为变化 `refactor` PR（涉及上游骨架文件遵循第四节先评估同步冲突），冷门稳定旧文件保持不动。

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

## 七、原子化工程技能（按需渐进加载）

仓库在 `.agents/skills/` 下内置了高信噪比原子工程技能（Codex、Claude、Antigravity、Gemini CLI、Cursor 等均支持项目级自动发现）。仅在进入对应阶段时按需读取，避免一次性塞满上下文：

| 工程阶段 / 触发场景 | 技能入口 |
| --- | --- |
| 设计或评审模块边界、包/类接口深度与信息隐藏 | [.agents/skills/software-design-philosophy/SKILL.md](.agents/skills/software-design-philosophy/SKILL.md) |
| 新建文件、文件跨越 `300 行`（Amber/Red）或给存量大文件挂窄钩子/规划子域拆分 | [.agents/skills/module-sizing-and-splits/SKILL.md](.agents/skills/module-sizing-and-splits/SKILL.md)（执行 `> 400 行` 拆分时再按需读 [references/progressive-ratchet-and-seams.md](.agents/skills/module-sizing-and-splits/references/progressive-ratchet-and-seams.md)） |
| 函数/模块内消除深层嵌套、冗余包装与死标志（零行为变化清理） | [.agents/skills/code-simplification/SKILL.md](.agents/skills/code-simplification/SKILL.md) |
| Bug 红绿复现、公共接缝（Seam）行为测试与紧凑表驱动边界矩阵 | [.agents/skills/tdd/SKILL.md](.agents/skills/tdd/SKILL.md) |
| 单一关注点原子提交、`refactor` 与 `fix`/`feat` 分离、脱敏自查与 PR 交付 | [.agents/skills/git-workflow-and-versioning/SKILL.md](.agents/skills/git-workflow-and-versioning/SKILL.md) |
| 通过内置 CLI 管理 Sub2API 后台账号、分组、代理与兑换码 | [skills/sub2api-admin/SKILL.md](skills/sub2api-admin/SKILL.md) |
