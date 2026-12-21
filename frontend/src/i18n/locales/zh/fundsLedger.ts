export default {
  title: '资金渠道流水记录', unit: '统一单位：人民币（CNY）',
  from: '开始时间（含）', until: '结束时间（不含）', calculate: '计算利润',
  today: '今天', last7: '最近 7 天', thisMonth: '本月',
  timezone: '时间按 {timezone} 选择和显示。', updated: '查询时间：{time}',
  income: '总充值', cost: '总成本', profit: '利润', margin: '利润率', knownOnly: '已记录金额',
  formula: '利润 = 总充值 − 总成本；利润率 = 利润 ÷ 总充值 × 100%。全部按系统人民币金额统计，不做汇率换算。总充值为 0 时，利润率显示“—”。',
  unknownIncome: '有 {count} 条充值未保存金额，未计入顶部合计；当前利润仅反映已记录金额。',
  bookValue: '其中 {count} 条充值采用系统入账金额，按人民币记账口径统计。',
  refundNote: '该时段有 {count} 条带退款记录的订单。本页按充值原额计算，不扣除退款；退款信息可在用户充值记录中核对。',
  legacyCards: '该时段有 {count} 笔历史卡网订单缺少兑换码关联，其留存入账流水已按统一规则收录，不重复累加订单。',
  incomeDetails: '充值收入明细', costDetails: '渠道成本明细', amount: '金额（人民币）',
  notCounted: '金额未记录，未计入', empty: '该时段暂无记录。', page: '第 {page} 页 · 共 {total} 条',
  invalid: '请选择有效的时间段，结束时间须晚于开始时间。',
  failed: '查询未完成，已保留上一份结果及其时间段。请重试或缩小范围。', loading: '正在汇总所选时段…'
}
