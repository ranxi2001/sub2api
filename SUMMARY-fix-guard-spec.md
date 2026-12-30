# #1578 凭证运营测试修复

基线 `0bcd44cd1` 上按名称分别运行 CI 报告的四例，均通过。当前分支的 OpsSideTabs 给导航按钮传递了 test ID，共用组件契约未保证这一点。为模拟合并后的 DOM，临时将按钮的 test ID 绑定替换为 `role="tab"`。此时仅报告中的四例失败，均在获取规则入口 `guard-tab-rules` 时中断，另 46 例通过。未直接核实 CI 运行时的 DOM。

将八处切换操作统一按 tab 角色和精确文案定位，兼容本分支 nav 内的原生按钮。测试翻译桩返回 `tokenGuardV2.accountsTab` 和 `tokenGuardV2.rulesTab`。模拟环境下修复后 50/50 通过。已恢复原组件，未改页面、断言或请求时序。原用例继续检查筛选、秒数换算、刷新保留编辑值、动作后回读和保存期间的双向互斥。

## 验证

- `vitest run TokenGuardV2View SuppliersView OpsSideTabs` 在原组件上分别通过 50、6、1 例，无跳过。改动文件 ESLint 通过。
- pnpm 12 的依赖预检拒绝运行 typecheck，直接调用已安装的 `vue-tsc --noEmit` 通过。默认配置排除测试，另用临时配置继承前端配置并显式包含本 spec，发现既有密码输入框的元素类型过宽。为该查询补上 `HTMLInputElement` 泛型后复查通过，运行时断言不变。
- `git diff --cached --check` 通过。对本次暂存 diff 用 `grep -Ei` 检查运营方关键词、URL、内网地址及本地域名，0 命中。未跑全量前端测试或浏览器联调。

Codex（GPT-6，推理强度未手动设置）参与分析、修改、验证和文档编写。
