export default {
  "title": "用户充值记录",
  "autoRefresh": "自动刷新 · 5 秒",
  "refresh": "刷新",
  "description": "汇总已付款订单与到账流水。订单金额和入账额度分别标注，退款保留原记录与最新状态；不会重复计算支付订单对应的到账流水。",
  "account": "用户账号",
  "search": "邮箱、用户名或用户 ID",
  "source": "充值来源",
  "method": "充值方式",
  "allSources": "全部来源",
  "allMethods": "全部方式",
  "period": "时间范围",
  "allTime": "全部历史",
  "last30": "最近 30 天",
  "last7": "最近 7 天",
  "query": "查询",
  "updated": "最近更新：{time}",
  "historyPage": "历史分页使用固定查询时间，返回第一页恢复自动更新。",
  "loading": "正在更新…",
  "failed": "更新失败，已保留上次结果。请重试或缩小时间范围。",
  "legacyCards": "此范围有 {count} 笔历史卡网自动订单未保存兑换码关联；对应留存的到账记录统一列入“卡网手动／兑换码”，不重复追加订单。历史支付方式不据此猜测。",
  "amount": "充值金额",
  "currency": "币种",
  "time": "充值时间",
  "status": "状态",
  "unknown": "未记录",
  "deletedUser": "已删除或未知用户 #{id}",
  "refund": "已退款 {amount} {currency}（订单币种）",
  "empty": "当前范围没有充值记录。",
  "pagination": "第 {page} 页 · 共 {total} 条",
  "sources": {
    "payment": "在线支付",
    "card_auto": "卡网自动",
    "redeem": "卡网手动／兑换码",
    "admin": "管理员充值"
  },
  "kinds": {
    "balance": "余额充值",
    "subscription": "订阅充值"
  },
  "bases": {
    "paid": "实付金额",
    "order_amount": "支付订单金额",
    "credited": "入账额度（非实付）"
  },
  "methods": {
    "binance_pay": "币安 UID 转账",
    "okx_pay": "OKX UID 内部转账",
    "bepusdt": "BEpusdt 加密货币",
    "easypay": "易支付",
    "alipay": "支付宝",
    "wxpay": "微信支付",
    "stripe": "Stripe",
    "airwallex": "Airwallex",
    "unknown": "未记录"
  },
  "states": {
    "PAID": "已付款，待到账",
    "RECHARGING": "正在到账",
    "COMPLETED": "已完成",
    "FAILED": "付款后处理失败",
    "REFUND_REQUESTED": "申请退款",
    "REFUNDING": "退款中",
    "REFUND_PENDING": "退款待确认",
    "PARTIALLY_REFUNDED": "部分退款",
    "REFUNDED": "已退款",
    "REFUND_FAILED": "退款失败"
  }
}
