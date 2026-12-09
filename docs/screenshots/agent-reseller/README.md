# 代理商界面取证

使用当前 Vue 页面组件、本地 Vite 和虚构接口数据，未连接生产数据库或供应商。

- `admin-light.png`：选择示例代理商后的分组进货倍率、消费分润与结算操作。
- `agent-only.png`：关闭充值返佣、开启消费分润，仍显示邀请链接、客户、分组调价与消费流水。
- `agent-mobile-dark.png`：390px 深色界面，宽表格在各自容器内横向滚动。

页面来自 manifest 记录的提交，外层 AppLayout 与认证/API 为 mock；不代表生产部署、真实数据库或完整导航验收。截图脚本还检查管理员关闭新功能提示后，刷新页面不再显示该提示。没有发送模型请求、支付或实际结算。

重拍：`node frontend/scripts/screenshot-agent-reseller.mjs frontend /path/to/playwright/index.mjs`；代理侧设置 `AGENT_PREVIEW_ROLE=agent`。需要已安装 Vite/Vue 与 Playwright 浏览器，监听本机 4197，所有非本地请求被阻止。
