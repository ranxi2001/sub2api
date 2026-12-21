# 渠道充值与资金流水截图

以下图片来自实际 Vue 组件和独立模拟 API，不是生产页面或设计稿。账号、渠道名称、余额、充值和成本均为虚构数据；没有调用真实支付平台。

- 改前源码：c93472173a7ae154e15818bb142e761c9ae4403d
- 改后源码：f521c625275a38aa9a25654e0157c3404e49e104
- 显示时区：Asia/Shanghai
- 入口：/admin/channel-config 的嵌入式 AccountOpsView
- 截图用组件预览容器，不表示整个后台路由或真实接口已经验收。
- 记录弹窗保存仅写入模拟浏览器数据；随后截图的成本合计包含本次示例 500 元充值。
- 采集信息见 [manifest.json](manifest.json)。

| 场景 | 图片 |
| --- | --- |
| 原规则与通道界面 | [before.png](before.png) |
| 原操作列增加两个按钮 | [channel-actions.png](channel-actions.png) |
| 固定当前渠道的充值登记 | [record-dialog.png](record-dialog.png) |
| 第三个页签：渠道成本 | [channel-costs.png](channel-costs.png) |
| 第四个页签：用户充值记录 | [user-recharges.png](user-recharges.png) |
| 第五个页签：人民币收支与时间筛选 | [funds-ledger.png](funds-ledger.png) |
