# 已付款失败订单复核

实际 AdminOrdersView、OrderTable、BaseDialog 与仓库 CSS；外壳和 HTTP 使用虚构数据，不是生产或支付网络验收。组件源码为 `c4f1f25634a8ee1a0b7178fbc7f498e77c600463`，before 基线为 `7d6f913be62bd56106ef6f1e4461788de5f7ce8d`。

远程 CI 的确认/取消断言通过，但首次 after 图片捕获了动画中间帧，已废弃。截图脚本增加等待弹窗动画结束后，使用相同 lockfile 的现有本地依赖定向重跑并目视验收；两张图片完整显示，页面错误为空，取消零请求、确认发送 `{confirm:true}`。

命令（应用 worktree 根目录）：`PLAYWRIGHT_ROOT=/tmp/sub2api-1189-browser-tools EVIDENCE_DIR=/tmp/sub2api-review-20261207/payment-ui-fixed node .github/scripts/payment-review-evidence.mjs`。没有运行本地 Go 测试、lint、类型检查或构建。
