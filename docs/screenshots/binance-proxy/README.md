# 币安代理配置与付款页返回入口

入口：系统设置 → 支付 → 管理服务商 → 编辑币安 UID 实例；以及 `/payment/binance?order_id=42`。

这些截图来自实际 Vue 组件的本地渲染，使用虚构服务商、UID 和订单、mock 支付 API。没有连接生产或 Binance。`manifest.json` 记录源码 SHA、基线、浏览器错误和点击后的本地路径。

- `proxy-before.png` / `proxy-after.png`：增加可选代理地址前后。
- `proxy-clear.png`：勾选清除已保存代理；需要点击保存才提交。
- `payment-before.png` / `payment-after.png`：已到账页面；新增返回主页，返回充值改用实际路由。

本地点击确认返回充值的目标是 `/purchase`，返回主页的目标是 `/dashboard`。这只覆盖组件链接和本地路由导航，不代表整页权限守卫、真实接口或资金流程已验收。
