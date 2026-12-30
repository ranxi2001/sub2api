import fundsLedger from './fundsLedger'
import userRecharges from './userRecharges'
import publicTransit from './publicTransit'
import subsiteAdmin from './subsiteAdmin'
import companySites from './companySites'
import teams from './teams'
import loadBalancer from './loadBalancer'
import videoTasks from './videoTasks'
import connectHub from './connectHub'
import billing from './billing'
import imageUsage from './imageUsage'
import coupon from './coupon'
import qqbot from './qqbot'
import upstreamPools from './upstreamPools'
import matureProviders from './matureProviders'
import autoCredit from './autoCredit'
import accountPerformance from './accountPerformance'
import apiKeyModelPolicy from './apiKeyModelPolicy'
import lottery from './lottery'
import accountTestTiming from './accountTestTiming'
import openaiAuth from './openaiAuth'
import upstreamEntities from './upstreamEntities'
import channelConfig from './channelConfig'
import priceCatalog from './priceCatalog'
import customUpstream from './customUpstream'
import taskPriceMatrix from './taskPriceMatrix'
import taskPrices from './taskPrices'
import mediaGeneration from './mediaGeneration'
import profitOps from './profitOps'
import upstreamOps from './upstreamOps'
import channelOps from './channelOps'
import ipAudit from './ipAudit'
import usageApi from './usageApi'
import connections from './connections'
import securityRecords from './securityRecords'
import siwc from './siwc'
import priorityScheduling from './priorityScheduling'
import qualityOps from './qualityOps'
import controlledExperiments from './controlledExperiments'
import accountOps from './accountOps'
import aiOps from './aiOps'
import aiOpsFoundation from './aiOpsFoundation'
import aiOpsControl from './aiOpsControl'
import openaiRelogin from './openaiRelogin'
import pelicanTests from './pelicanTests'
import modelTrace from './modelTrace'
import tokenGuardV2 from './tokenGuardV2'
import adminAccessKeys from './adminAccessKeys'
import mcp from './mcp'
import landing from './landing'
import common from './common'
import dashboard from './dashboard'
import channelMonitorV2 from './channelMonitorV2'
import channelMonitorV3 from './channelMonitorV3'
import supportTickets from './supportTickets'
import batchImage from './batchImage'
import overview from './admin/overview'
import resources from './admin/resources'
import channels from './admin/channels'
const admin = { ...overview, ...resources, ...channels }
import misc from './misc'

import requestTiming from './requestTiming'
import latencyObservability from './latencyObservability'

import autoConfig from './autoConfig'

import errorInsights from './errorInsights'

export default {
 subsiteAdmin,companySites,
 teams,
  loadBalancer,
  videoTasks,
  connectHub,
  billing,
  errorInsights,
  imageUsage,
  coupon,
  ...qqbot,
  upstreamPools,
  matureProviders,
  apiKeyModelPolicy,
  autoCredit,
 accountPerformance,
	lottery,
  accountTestTiming,
  openaiAuth,
  upstreamEntities,
  usageApi,
  ipAudit,
  connections,
  securityRecords,
  siwc,
  autoConfig,
  priorityScheduling,
  qualityOps,
  channelOps,
  upstreamOps,
  channelConfig,
  priceCatalog,
  customUpstream,
  taskPriceMatrix,
  taskPrices,
  mediaGeneration,
  profitOps,
  userRecharges,
  fundsLedger,
  controlledExperiments,
  usageDiscount: {
    enable: "启动用量优惠",
    stop: "停用优惠",
    publish: "应用新规则",
    on: "生效中",
    waiting: "等待每日更新",
    unknown: "状态待确认",
    running: "生效规则 v{revision} · 今日已发布 {count} 条专属倍率",
    refresh: "刷新状态",
    publishHint: "保存草稿并预览昨日后，可确认启用。仅修改草稿不会改变计费。",
    publishError: "状态更新失败，请刷新核对最新规则。",
    confirmHint: "昨日用量费用满 {minimum} USD 的前 {n} 名，榜首毛利率让利 {cap}%，曲线为{curve}，另有 {count} 个分组单独设置。确认后对符合条件的新请求生效，每日按北京时间更新。",
    stopHint: "确认后，新请求停止享受自动优惠。手动专属倍率和已结算账单保持不变。",
    liveRate: "今日自动倍率",
    published: "已发布",
    hasGrant: "今日有优惠",
    simpleMode: "简易模式不提供用量优惠。",
    algorithm: "优惠曲线",
    reciprocal: "分段倒数（默认）",
    linear: "分段线性",
    saveDraft: "保存全局草稿",
    draftSaved: "全局草稿已保存。",
    draftFailed: "保存失败，输入已保留。请稍后重试。",
    reloadDraft: "重新读取草稿",
    distribution: "昨日消费分布",
    topBand: "约在前 {percent}%",
    lowSpend: "较低消费",
    highSpend: "较高消费",
    chartLegend: "柱：人数分布 · 高亮：我的位置 · 点线：优惠档位走势（示意）",
    chartAlt: "从低到高共 {total} 档，我在第 {bin} 档。",
    viewYesterday: "查看昨日排名",
    rankSummary: '分组 #{group} · 我的昨日排名：第 {rank} 名',
    siteRankSummary: '我的昨日全站排名：第 {rank} 名',
    rateHint: '分组专属倍率可在 API 密钥页查看。',
    privateNote: "模拟视角只显示本人的全站名次和匿名分布。",
    privateTitle: '用户视角（模拟）', view: '查看此人视角',
    title: "用量优惠",
    off: "未启动",
    scope: "按昨日全站用量费用排名，按分组成本和让利规则计算今日专属倍率。",
    minimum: "最低用量费用（USD）",
    top: "入榜人数上限",
    cap: "榜首毛利率让利（%）",
    loading: "正在汇总用量…",
    preview: "预览昨日",
    error: "未能读取用量，请稍后重试。",
    caveat: "适用于按量结算的中转站。按使用记录统计，含待付费用。地板取不高于组价的最高已配置成本，成本缺失时不降价。特殊价卡、冲正与合同价需另行核对。",
    empty: "暂无用户达到本次门槛。",
    rank: "排名",
    user: "用户 ID",
    spend: "昨日全站用量费用",
    discount: "默认让利",
    manual: "当前专属倍率",
    estimate: "预计采用倍率",
    groupRates: "倍率明细",
    groupRate: "原始倍率",
    floor: "成本地板",
    conflict: "草稿已被他人更新，请重新读取后再编辑。",
    invalid: "设置无效，请检查金额与让利范围。",
    draftError: "全局草稿加载失败。",
    rules: "全站优惠规则",
    timezone: "昨日 · 北京时间",
    curve: "各名次毛利率让利",
    editGroups: "分组让利与批量编辑",
    overrideCount: "{count} 组单独设置",
    marginHint: "按原毛利率相对让利，最终倍率向上取整至 4 位小数。",
    allGroups: '全部分组',
    spentGroups: '昨日有消费',
    maintained: '维持现价',
    board: "全站入榜用户",
    start: "设置最低费用并点击「预览昨日」，查看全站排名和分组倍率。",
    payers: "有消费的用户",
    requests: "{count} 次请求",
    qualified: "入榜人数 / 名额",
    share: "占全站费用 {percent}%",
    benefit: "预计可降价人数",
    unchanged: "另有 {count} 人维持现价",
    overrideNote: "默认跟随全局 {cap}%。可直接修改单行，或勾选后批量应用。填 0 表示不让利，清空恢复跟随。完成后保存全局草稿。",
    retryGroups: "重新读取分组",
    searchGroup: "搜索分组名称或 ID",
    onlyOverrides: "仅看单独设置",
    selectResults: "全选搜索结果（{count}）",
    selectAll: "选择全部分组（{count}）",
    chosen: "已选 {count} 组",
    apply: "应用到所选",
    inherit: "恢复跟随",
    clear: "取消选择",
    custom: "单独设置",
    global: "跟随全局",
    noMatches: "没有匹配的记录",
    coverage: "分组优惠覆盖",
    usage: "使用记录排行",
    drill: "点击用户查看入榜详情。未入榜用户没有试算结果。",
    group: "分组",
    eligible: "适用人数",
    existing: "已有优惠",
    improved: "预计可降",
    observed: "昨日有低价记录",
    observedHint: "昨日记录倍率来自使用记录，低于当前组价只说明曾按更低倍率计费。当前专属倍率来自手动设置，预计采用倍率仅供试算。",
    detail: "操作",
    userRates: "用户 #{id} 的倍率对比",
    yesterday: "昨日费用",
    observedRate: "昨日记录倍率",
    reduction: "实际试算让利",
    outcome: "试算结果",
    searchUser: "搜索用户 ID",
    noReduction: "未设置让利",
    missingCost: "成本不完整",
    noFloor: "无可用地板",
    noMargin: "成本等于组价",
    keepManual: "保留专属价",
    rounded: "取整后无降幅",
  },
  accountOps,
  aiOps,
  aiOpsFoundation,
  aiOpsControl,
  openaiRelogin,
  pelicanTests,
  modelTrace,
  tokenGuardV2,
  requestTiming,
  latencyObservability,
  adminAccessKeys,
  mcp,
  apps: {
    adminDescription: '管理 OAuth 应用和用户授权，查看各应用的调用量与费用。',
    accountChanged: '登录账号已变更，请重新打开应用。',
    group_unavailable: '分组不可用，请确认分组权限或订阅状态。',
    model_unavailable: '默认模型不可用，请联系管理员。',
    loading: '正在读取应用配置…',
    connecting: '正在连接{name}…',
    authorizing: '正在检查授权…',
    entering: '正在进入{name}…',
    windowHint: '此应用将在新窗口中打开。',
    reloadPage: '重新加载',
    app_not_found: '应用不存在，请检查菜单的 Client ID。',
    embedError: '内嵌配置异常，请检查应用配置和允许的父来源。',
    startupFailed: '应用初始化失败，请重新加载或在新窗口打开。',
    launchTimeout: '应用未响应，请重新加载或在新窗口打开。',
    requestError: '应用请求失败，请检查网络连接后重试。',
    app_disabled: '应用已停用。',
    invalid_scope: '申请的权限与应用配置不符。',
    title: 'OAuth 应用', grants: '已授权应用', authorize: '授权访问', managed: '应用托管', open: '在新窗口打开',
    error: '操作失败，请检查应用配置或重新发起授权。', cost: '授权后会创建或复用专属 Key，模型调用将从以下来源扣费。',
    wallet: '钱包', subscription: '订阅', quota: '累计消费上限 (USD)', unlimited: '不限', revoke: '撤销授权',
    create: '创建应用', rotate: '轮换密钥', once: '客户端密钥仅显示一次，请保存在应用后端。', empty: '暂无记录',
    confirm: '确认执行此操作？', change: '仅修改名称、描述、图标或默认模型可保留授权。其他配置变更需重新授权。', calls: '调用次数', spend: '消费 (USD)', last: '最近使用', user: '用户',
    name: '名称', icon: '图标', description: '用途', launch_url: '启动地址', redirect_uris: '回调地址（每行一个）',
    allowed_parent_origins: '允许的父来源（每行一个）', allowed_models: '模型白名单（每行一个，留空沿用分组）',
    edit: '编辑应用', group_id: '计费分组', default_model: '默认模型', auto_create_key: '自动创建专属 Key', active: '启用', disabled: '停用',
    iframe: '内嵌', window: '新窗口', auto: '自营应用自动授权', manual: '首次确认', allowed: '允许', required: '必需', permission: '权限',
    section_identity: '应用接入', section_access: '模型与计费', optional: '可选', off: '关闭',
    generate: '自动生成', configureModels: '配置分组与模型',
    loginOnly: '仅用于登录时，无需配置分组、模型或专属 Key。需要保持登录时，请允许离线刷新授权。',
    icon_modes: { icons: '内置图标', upload: '上传图片', url: '图片链接' },
    chooseIcon: '选择图标', iconSafe: '仅更换或移除图标，已有授权保持有效。',
    iconGroups: { ai: 'AI 与创意', chat: '沟通协作', office: '办公与数据', dev: '开发与安全', general: '通用' },
    dropIcon: '点击上传、拖入或粘贴图片', iconLinkHelp: '使用公开可访问的 HTTPS 图片。请勿在链接中包含密钥或私人信息。',
    invalidIconURL: '请输入有效的 HTTPS 图片链接，不能包含账号、密码或片段。',
    searchIcons: '搜索图标', iconColor: '图标背景颜色', iconUploadHelp: '支持 PNG、JPG、WebP，原图最大 2 MB，自动缩放并转换为 WebP。', iconUploadInvalid: '图片无法读取或格式不支持，请选择 PNG、JPG 或 WebP。',
    iconUrlPlaceholder: 'https://example.com/icon.png', applyIconUrl: '使用图标', iconLoadFailed: '图片暂时无法显示，将使用默认图标。',
    client_id_placeholder: '例如 my_editor', client_id_help: 'Client ID 仅支持 1 到 64 位英文字母、数字、下划线和连字符。',
    name_placeholder: '例如 智能编辑器', icon_placeholder: 'https://app.example.com/icon.png', launch_placeholder: 'https://app.example.com', description_placeholder: '向用户说明授权用途',
    invalidName: '请输入 1 到 72 个字符的应用名称。', invalidLaunch: '请输入 HTTPS 启动地址，不能带查询参数、通配符或片段。',
    redirect_uris_help: '启用时至少登记一个完整的 HTTPS 回调地址，不带查询参数、通配符或片段。',
    allowed_parent_origins_help: '填写承载应用的 HTTPS 站点来源，不能带路径、末尾斜杠或与应用同源。',
    sameOrigin: '内嵌应用的 HTTPS 回调地址须与启动地址同源，不能带查询参数、通配符或片段。', useSite: '添加当前站点',
    allowed_models_help: '留空沿用分组范围，填写后仅允许列表中的模型。',
    display_mode: '打开方式', consent_mode: '授权确认', consent_help: '自动授权会跳过用户确认，仅适用于可信的自营应用。',
    retention: '调用次数和消费仅统计近 7 天内保留的请求日志。清理日志不会重置累计额度。',
    modelPreference: '可选，仅用于初始化渠道，不限制登录或可用模型。',
    default_model_placeholder: '选择或输入模型 ID', quota_help: '每位用户的专属 Key 单独计费，0 表示不限额。',
    auto_create_key_help: '授权时为每位用户创建或复用独立 Key，调用消费记入用户账户。',
    keyWarning: '尚无专属 Key 的用户将无法授权调用模型。', invalidQuota: '请输入大于或等于 0 的消费上限。',
    noGroup: '未绑定分组', chooseGroup: '查看或调用模型需要选择分组。', retryGroups: '分组加载失败，点击重试',
    invalidModel: '请填写默认模型。白名单须包含默认模型，且不支持通配符。',
    scope_help: '可选权限由应用按需申请，必需权限须在每次授权时申请。',
    scope_required: '启用前至少选择一项权限。', parent_origin_required: '内嵌应用必须设置至少一个允许的父来源。',
    channelRequirements: '领取渠道密钥时，请关闭 OAuth 查看模型和调用模型权限，开启自动创建 Key，并留空应用模型列表。',
    scopes: { profile: '读取用户标识与昵称', email: '读取邮箱', 'balance:read': '查询余额或订阅', 'usage:read': '查询应用消费', 'models:read': '查看模型', 'channel:read': '领取并保存长期 API Key，可调用分组内全部获准模型并产生费用，撤销应用授权后停用', 'inference:invoke': '调用模型', offline_access: '离线刷新授权' }
  },
  ...landing, ...publicTransit,
  ...common,
  ...dashboard,
  ...channelMonitorV2,
  ...channelMonitorV3,
  ...supportTickets,
  ...batchImage,
  admin,
  ...misc,
}
