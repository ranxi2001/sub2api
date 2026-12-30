# #1576 利润看板切换测试

修改前在 96e9ec772 单跑目标用例、设置 CI=true TZ=UTC 重跑及运行整组均通过，无法确认 CI 失败根因。该提交已经把旧 ID 换成左栏 ID。页面首次进入现金口径才挂载面板，切走后保留实例，原请求次数、下钻日期和客户记录断言均通过，未发现业务回归。

左栏实际使用 nav 内的原生 button，没有 tab 角色。测试改用按钮及其与文案一致的 aria-label 定位，往返时检查 aria-current，并等待异步更新后核对请求次数。保留全部原断言，未改页面。

## 验证

pnpm 因依赖同步检查拒绝执行，改用 frontend 下已安装的本地工具。

- `CI=true TZ=UTC vitest run ProfitOperationsView.spec.ts` 通过 32/32，目标文件 ESLint 通过。
- `vue-tsc --noEmit` 通过。默认配置排除测试，另用临时配置纳入该 spec，改动行无错误。仅未改动的夏令时用例第 232、233 行报告 TS2551，bounds 元素未收窄为 Date。
- 暂存 diff 的 grep 检查覆盖 URL、常见域名后缀、IPv4 和本地主机名，0 命中。未运行全量前端测试和远端 CI。
