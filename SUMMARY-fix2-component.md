# OpsSideTabs 第二轮修复

每个页签按钮使用条目 label 作为 aria-label，传入可选 testid 时才输出 data-testid。仅修改组件与组件测试，保留既有断言。

- 修复前新增的两条断言均失败。修复后 Vitest 通过 OpsSideTabs 3 项、LoadBalancerView 18 项，共 21 项。
- pnpm 的依赖一致性检查阻止执行，改用前端已安装的本地二进制。全量 `vue-tsc --noEmit` 退出码为 0。
- `git diff --cached --check` 通过。对暂存 diff 用 `grep -Ei` 检查域名、URL、IP 和本地主机名，0 条命中，人工复核未发现运营方域名或内部地址。
