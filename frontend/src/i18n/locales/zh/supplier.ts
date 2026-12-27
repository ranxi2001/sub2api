export default {
  supplierPortal: {
    ops: '跑付运维', board: '分组看板', settings: '跑付设置', suppliers: '供应商', supplier: '供应商',
    invited: '通过供应商邀请注册，注册后自动开通供应商身份', identity: '供应商身份', identityHint: '关闭后，该用户的供应商账号将暂停。',
    inviteLink: '供应商注册链接', resetInvite: '重置邀请链接', resetWarning: '重置后旧链接立即失效，确定重置吗？',
    supplierCount: '供应商数', pendingCount: '待核定账号数', supplyingCount: '在供账号数', disabledCount: '已停用数',
    supplierName: '名称', contactInfo: '联系方式', source: '来源', sources: { invite: '邀请注册', grant: '身份授予', admin: '管理员创建' },
    accountCount: '账号数', countHint: '看板和待核定队列中的账号，按账号去重', defaultRate: '默认结算倍率', active: '已启用', disabled: '已停用',
    edit: '编辑供应商', loginPending: '已创建供应商，尚未创建登录账号。可修改后重试。', actionError: '操作失败，请重试。',
    supplying: '在供', paused: '暂停', unscheduled: '停调度', effectiveRate: '生效倍率', groupName: '分组', unbound: '未入组', reason: '原因',
    reasons: {
      pending_rate: '待核定倍率', no_rule_matched: '无规则命中', policy: '被供给策略拒绝',
      supplier_binding_forbidden: '被供给策略拒绝', group_unavailable: '分组不可用'
    },
    rules: '自动入组规则', addRule: '添加规则', pattern: '模型前缀', patternHint: '按前缀匹配，留空匹配全部模型', targets: '目标分组',
    overrides: '按供应商覆盖', choose: '选择供应商', clearOverride: '清除覆盖', reevaluated: '未入组账号已重新评估',
    ruleRequired: '请为每条规则填写平台并选择目标分组。', addKey: '添加密钥', batchHint: '可粘贴多行密钥，每行一个，最多 100 个。批量账号名自动追加序号。',
    deleteAccount: '删除账号', deleteConfirm: '确定删除账号「{name}」吗？此操作无法撤销。',
    batchLimit: '本次粘贴超过 100 个密钥，请分批粘贴。',
    title: '供应商控制台', overview: '概览', accounts: '账号', usage: '用量', billing: '每日计费明细',
    refresh: '刷新', empty: '暂无供应商账号', name: '账号名称', platform: '平台', type: '类型', key: 'API 密钥',
    base: '上游地址', declaredRate: '申报倍率', settlementRate: '结算倍率', import: '提交账号', pending: '待审核',
    approved: '已通过', rejected: '已驳回', allowDistillation: '允许承接蒸馏任务', forbidDistillation: '禁止用于蒸馏',
    forbidCoding: '禁止用于编码标注', allowHint: '默认关闭，开启后可承接蒸馏任务。',
    forbidDistillationHint: '拒绝使用此账号进行蒸馏。', forbidCodingHint: '拒绝使用此账号进行编码标注。',
    save: '保存策略', start: '启动', stop: '停止', requests: '请求数', accrued: '累计金额', concurrency: '并发',
    rpm: 'RPM', tpm: 'TPM', date: '日期', from: '开始日期', to: '结束日期', apply: '应用日期', rateHistory: '倍率变更', oldRate: '原倍率', model: '模型', error: '无法加载供应商数据', adminTitle: '供应商管理',
    review: '待核定', create: '新建供应商', contact: '联系人', note: '结算说明', email: '登录邮箱',
    password: '临时密码', createLogin: '创建登录账号', approve: '设倍率通过', reject: '驳回', rate: '结算倍率', disable: '停用', enable: '启用', groups: '供给策略', distillationGroup: '蒸馏分组', codingGroup: '编码标注分组'
  }
}
