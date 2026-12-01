# AI 运维数据基础与应急兜底

本目录仅保留历史验证说明与来源（provenance）。原 PR1140 提交 `4b5b92f697e1e701b3c9cf3bfb8fe623756c3cd8` 中的三张对比 PNG 已按贡献规范移出当前源码树；PR 原生附件由父级维护者另行补充，此处不提供尚未上传的附件链接。

- 历史桌面与移动端渲染：实际 Vue 页面、虚构 API 数据，渲染提交 `fa11cd6fa02c9f48c266c4c824cd29b3471ef074`，来源 [CI 46712672992](https://github.com/ranxi2001/sub2api/actions/runs/46712672992)。原文件名为 `desktop.png`、`mobile.png`。桌面展示组/模型/窗口、原口径组级 SLA、模型容量错误、候选资格、策略和事件入口；移动端历史记录为 390px 单列筛选栏，无横向溢出。
- `verification.json`：上述历史 mock 渲染的实际组件、浏览器错误、模拟交互与网络边界记录；本次修复未重新运行这些断言。
- 早期界面参照：旧 AI 运维诊断/受控执行页面，原文件名为 `historical-before.png`，提交 `08bde856042167cfbb5251cafc303a60493d5b6c`，来源 [CI 41977567961](https://github.com/ranxi2001/sub2api/actions/runs/41977567961)。仅作历史参照，不代表当前 production 基线的重新渲染。

历史截图与验证元信息仅记录虚构数据下的页面渲染与交互，不证明本次 foundation HTTP 修复、生产数据、真实 SDK、实际收费或跨节点执行。本 PR 的后端与 PostgreSQL 事务回归需单独列证据。渲染脚本与断言继续保留在 `.github/scripts/ai-ops-screenshot.mjs`。
