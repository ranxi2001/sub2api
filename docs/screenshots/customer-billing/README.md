# 统一账单

入口 `/billing`，订单标签复用原 `UserOrdersView`（筛选、分页、取消、退款），兑换标签复用原 `RedeemView`（表单、到账状态、历史分页）。旧 `/orders`、`/redeem`、`/purchase`、`/subscriptions` 保持原入口。

可用/冻结/总额度共享 auth store，今日实扣与更新时间直接复用 #1180 的 useCustomerSummary，统计自然日显示服务器 IANA 时区与 UTC 偏移；手动刷新或进入页面读取当前用户，兑换成功沿用原刷新逻辑；03 的共享摘要监听同用户余额变化后强刷，避免各页面另造缓存。简易模式不挂载资金组件。支付未开启时不展示充值或订单，也不访问支付 API；订阅和余额充值开关分别生效。

订单金额保留原币种及到账额度展示，不把订单实付总额当作消费账本。链上支付继续由原收银台可用渠道提供，不新增独立链上充值或发票服务。

## 来源

参考 `kiss-kedaya/sub2api` 的 `7c17e8a01fcdd2cb2afcc2137269a91f6e57133d`，原提交修改 64 文件并引入 Nuxt UI、分站、独立 crypto/invoice 接口，无法作为账单独立 cherry-pick。

限定适配原 `BillingView.vue` 的 feature-gated 订单/兑换组织、`loadBillingData` generation/disposed 保护（应用于现有订单请求与兑换卸载），以及 `BillingView.spec.ts` 的 reactive 用户/设置 fixtures 和开关断言。没有引入原来的第二份今日消费缓存、订单转账本金额汇总及不存在的接口。支付动作和展示复用本 fork 已有组件，来源在提交的 Adapted-from 中保留完整 SHA。

## 验证

`.github/workflows/issue1177-billing.yml` 运行真实 Vue 回归和 `.github/scripts/issue1177-billing.mjs`。截图包含原订单入口、新账单、取消弹窗、兑换后余额、请求失败、390px 暗色、支付关闭。截图由 CI 渲染实际 Vue 页面与表格、弹层、CSS，认证/API/外层布局为虚构 fixture；不代表真实支付、生产或整站导航验收。

截图 PNG 与 evidence.json 只保留在 `billing-<head SHA>` CI artifact，不提交到 Git；PR 附件由协调任务统一处理。初次提交时尚未执行，实际结论以对应 head 的 workflow 与 artifact 为准。
