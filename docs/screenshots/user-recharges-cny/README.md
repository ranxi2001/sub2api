# 用户充值记录统一人民币

入口：渠道管理 → 第四个页签「用户充值记录」。

[改前截图](https://raw.githubusercontent.com/ranxi2001/sub2api/a5da6c62bb2d76f7f0492881d84d66e8faf488fd/docs/screenshots/channel-funds/user-recharges.png)来自此前功能 PR 的实际组件预览；[改后截图](after.png)由源码 66895f8caacd47c46a8854a5afe32f2e161752a2 的 AccountOpsView / UserRechargeTable 实际渲染，使用隔离模拟 API 和虚构账号、交易记录。截图不代表生产部署或真实财务数据验证。

改后 11 条示例覆盖在线支付、管理员、卡网自动和兑换码，币种均显示人民币（CNY），退款也显示人民币。币安示例采用订单人民币记账值 700，而非加密币数量 100；OKX 示例为 210，而非 30。中文显示时区为 Asia/Shanghai，浏览器未报告页面错误。金额来源与数据库去重由后端集成回归验证，不能由此模拟截图证明。

采集信息见 [manifest.json](manifest.json)。
