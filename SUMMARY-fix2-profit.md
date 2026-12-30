# 利润看板左栏定位二轮修复

在左栏内用 Testing Library 的 `getByRole('tab', { name })` 精确查询两个页签。页面传入的标签经现有 i18n mock 返回 `profitOps.cashTab` 和 `profitOps.usageTab`。用 Vue Test Utils 的 DOMWrapper 保留原点击和状态断言。补充开发依赖 `@testing-library/dom` 和锁文件，未改页面、组件或业务断言。

## 验证

- `CI=true TZ=UTC vitest run ProfitOperationsView.spec.ts` 通过 31/32。唯一失败的是现金口径下钻用例，首次查询现金页签即失败。Testing Library 的角色清单列出了两个正确名称，但角色均为 `button`。本地组件已有 `aria-label`，仅补标签仍无法匹配 `tab`。需正本组件提供 `tab` 角色后汇合验证。
- pnpm 9 冻结锁文件检查和目标文件 ESLint 通过。默认 `vue-tsc --noEmit` 通过，其配置排除了 spec。
- 暂存 diff 的增删行用 grep 检查 URL、常见域名后缀、IPv4 和本地主机名，0 命中。`git diff --cached --check` 通过。未运行全量前端测试或远端 CI。
- 临时配置纳入 spec 后，改动行无类型错误。仅原有夏令时用例第 234、235 行报 TS2551，日期联合类型未收窄。
