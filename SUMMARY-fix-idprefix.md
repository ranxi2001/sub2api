# OpsSideTabs 前缀修复

组件的 `idPrefix` 默认值为 `ops`，同时控制页签 ID 和 `aria-controls`。AccountOpsView 恢复原有 ID，ChannelConfigView 隐藏 costs、users、funds 的选择器重新匹配。LoadBalancerView 显式传入 `lb`，保留现有面板 ID。

## 验证

- 修复前新增用例期望 `ops-tab-costs`，实际得到 `lb-tab-costs`。修复后默认与自定义前缀均通过，原断言全部保留。
- 在 frontend 下执行 `pnpm exec vitest run OpsSideTabs LoadBalancerView AccountOpsView ChannelConfigView`，分别通过 3、18、28、8 例，共 57 例。未做浏览器目测。
- 全量 `pnpm typecheck` 和三个改动源码及测试文件的 ESLint 均通过。由于本机 pnpm 对锁文件配置的兼容性检查失败，运行时设置 `PNPM_CONFIG_VERIFY_DEPS_BEFORE_RUN=false`，使用现有依赖，未修改锁文件。
- `git diff --cached --check` 通过。对暂存 diff 用 `grep -Ei` 扫描 URL、域名和内部地址并人工复核，运营方域名及内部地址均为 0 处。
