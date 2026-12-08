# 币安 UID 收款

来源：[DeanZFC/sub2api-custom](https://github.com/DeanZFC/sub2api-custom)。从 `a29ea3134213c1ddcf7fda60d3212dc2d37e7c9f` 混合提交仅提取 UID 收款，provider 保留 `eb6d188fa4f2a123aae8532214a545bb01cf8465` 固定树的后续修正。未引入链上 USDT、QQ 签到及来源版本号。

## 配置与付款

在系统设置 → 支付中启用「币安 UID 转账」，添加同类型实例。填写收款 UID、只允许读取的 API Key / API Secret。API Key 必须属于这个 UID；不需要交易、提现、划转或商户 Binance Pay 权限。密钥沿用本站加密存储和列表脱敏，保存空值沿用现有凭据。没有配置实例或保持关闭时不会开放付款入口。

同一 UID 可接入多个站点；每单生成随机唯一备注，金额不附加识别尾数。同一数据库的多个接流节点可以使用同一实例。付款前系统检查 API 权限和 UID；错误时不显示收款指引。API 权限、地区和服务器出口可用性需用目标账户另行验收。

此通道支持余额充值及订阅。实例可选择 CNY、USD、EUR、GBP、JPY 计价，默认 CNY。余额充值倍率、阶梯优惠、手续费和订阅币种换算沿用现有链上收款规则，不强制 1 USDT = 1 USD。暂不支持充值优惠券。

系统设置中的「币安 UID 收款汇率」与链上 USDT 使用同一套配置：CoinGecko 汇率 API 地址/API Key、同步周期、CoinGecko 或币安 C2C 来源、买卖方向、固定调整值和手动锁定。可通过现有 `/admin/payment/bepusdt` 管理接口保存配置和同步。两种入口修改的是同一份配置，影响新订单，旧订单不重算。

最终法币实付金额除以共享汇率，向上取到两位小数作为应付 USDT；例如 66.00 / 6.6 = 10.00 USDT，66.01 / 6.6 = 10.01 USDT。法币订单金额、汇率、取价时间、基础 USDT 和最终完整 USDT 均保存到订单；API 不可用、选定来源缺失或按现有策略判断报价过期时拒绝新建单。恢复、查单和入账使用原快照，永不按当前汇率修改旧订单。


用户下单后在本站扫描币安官方接口生成的订单二维码，或点击打开币安付款。应付 USDT 最多两位小数，不附加尾数。手动 UID 转账时必须复制订单备注；二维码付款也要保留备注。同金额订单按随机订单备注区分。不能用链上提币、其他币种或拆单付款替代。订单列表可重新打开原付款页。

## 按订单生成官方二维码

后台实例可另填 `payApiKey` / `paySecretKey`，两项必须同时填写，且属于与收款 UID 相同的币安账户。它们用于 Pay 收款请求，和只读 SAPI 流水 Key 分开；不会给 SAPI Key 开交易/提现权限。

官方协议来源：[binance/binance-skills-hub receive.py](https://github.com/binance/binance-skills-hub/blob/3e13cce63e11233006ebc6f2bbaa3a24fb5a62e3/skills/binance/payment/receive.py)、[签名 common.py](https://github.com/binance/binance-skills-hub/blob/3e13cce63e11233006ebc6f2bbaa3a24fb5a62e3/skills/binance/payment/common.py)。

- `POST https://bpay.binanceapi.com/binancepay/openapi/user/c2c/createReceive`
- JSON：`currency: USDT`、`amount: 订单完整金额字符串`、`description: 每单随机唯一备注`。
- 签名串：毫秒时间戳、32 位随机 nonce、原始 JSON 请求体，各项以换行分隔并保留尾换行。HMAC-SHA512，十六进制大写。
- Header：`BinancePay-Timestamp`、`BinancePay-Nonce`、`BinancePay-Certificate-SN`、`BinancePay-Signature`。
- 响应要求 `status=SUCCESS`、`code=000000`，并核对 `data.currency`、`data.amount`、`data.shareLink`。本站按官方返回的 HTTPS `app.binance.com/uni-qr/` 链接渲染二维码，避免自行拼 UID/金额协议。当前严格要求响应返回币种与金额；账户未开放接口或响应缺少核验字段会拒绝新订单，需要按真实响应另行验收。

收款链接保存到原订单，刷新/重开付款页不重新生成。配置了 Pay 凭据后，生成失败不会悄悄退回手工付款；未配置 Pay 凭据的实例仍保留 UID 手填模式。后台保护两组凭据，列表不回显。完成/过期/取消后隐藏二维码和付款按钮。

该接口只创建收款请求，不发起付款、不代扣；付款仍由客户在币安 App 确认，到账依然通过 SAPI 流水核验。不能仅凭二维码创建成功给用户入账。Pay Key 与收款 UID 的账户一致性、实际扫码币种/金额和接口权限仍需真实账户验收。官方示例确认 createReceive 支持 description，第三方项目报告流水可返回 note，但 description → note 的精确回传尚未在目标账户验证。代码要求 note 完全匹配；若未回传，订单保留待核对，绝不仅按金额入账。用户提供的收款图及其中真实短链接不写入源码、文档或截图。

## 配置与付款示例图

以下为实际组件渲染，使用虚构订单和 mock API；对应本 PR 的两位小数、订单备注和动态二维码实现，用于配置教程，不代表真实支付或整站登录验收。

共享汇率配置：CoinGecko API 地址、同步周期、币安 C2C 来源和固定调整值。

![共享汇率配置](images/binance-uid/shared-rates.png)

付款页展示最终完整 USDT、收款 UID、二维码和截止时间；客户页面及订单接口不展示汇率，管理员保留订单汇率记录。用户按页面完整金额转账。

![UID 付款页](images/binance-uid/payment.png)

## 核验、恢复和退款

只调用官方读取接口 `/sapi/v1/pay/transactions`。仅接受 C2C、USDT、正向收入、正确收款 UID、精确两位金额、完全一致的订单备注和订单原始有效期内的付款；多笔不同流水同时匹配时停交付并要求人工核对。查询失败不视为付款成功。没有公开支付成功回调或客户端自报付款凭证入口。

订单最长 60 分钟。后台沿用单实例周期任务，另有公平轮询的 UID 恢复批次；多节点共享原领导锁。每组凭据缓存流水 10 秒，满 100 条递归拆分时间窗，单轮最多 16 次查询；数据不完整时不入账。发现超过原订单时限的转账不自动匹配。

在原有效期内付款、取消/过期后才被读取的订单可在创建后 23 小时内恢复。断网超出窗口或收到无法匹配的款项需人工核对。恢复窗口内保护原实例、UID、两组凭据和计价币种。

数据库订单备注和流水核销具有永久唯一约束；删除订单也不会释放备注或流水。相同金额可以并发下单；无备注、备注被改动或与订单不一致时不自动入账，不按金额猜测归属。

不支持自动退款，后台和用户退款开关强制关闭；人工退款在币安执行，本服务不会转账。

## 数据与回退

`410_binance_uid_payment.sql` 新增订单备注/流水核销两张表；`payment_orders.pay_amount` 继续存原精度法币金额，完整 USDT 以字符串保存在订单快照，无外键级联删除。已有支付方式仍按原币种精度解释。回退二进制不删除表、不修改既有法币金额；先关闭新订单入口，保留原实例与数据库直到待付款和恢复窗口结束。

本功能的 mock/数据库回归不代表完成真实币安账户和资金验收；源码整合、正式发布和生产启用分别进行。
