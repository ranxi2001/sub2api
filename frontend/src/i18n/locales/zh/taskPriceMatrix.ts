export default {
  title: '价格矩阵',
  intro: '以 {currency} 输入每项价格。Token 单价按百万 Token，其他单价按字段单位计。',
  draftHint: '矩阵从独立的空白草稿开始，不会导入当前公式；确认替换前会保留当前公式。',
  fields: '请先使用不重复的字段名，并为枚举填写不重复且非空的值。',
  limit: '条件组合超过 64 行，请减少枚举值或直接编辑公式。',
  rowCount: '共 {count} 个条件组合', allRequests: '所有请求',
  base: '基础费（{currency}）', baseRow: '第 {row} 行基础费（{currency}）',
  rate: '{currency} / {unit}', rateRow: '第 {row} 行，{field}，{currency} / {unit}',
  units: { second: '秒', count: '次', credit: '积分', token: 'Token' }, millionTokens: '百万 Token',
  preview: '预览公式', price: '请在每个输入框填写非负价格；不收费请填 0。',
  confirmHint: '确认后使用预览公式替换当前公式。在编辑器保持打开期间可以撤销。',
  apply: '替换公式', cancel: '取消', undo: '撤销矩阵替换',
}
