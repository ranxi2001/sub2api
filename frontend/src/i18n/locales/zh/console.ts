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
import matureProviders from './matureProviders'
import autoCredit from './autoCredit'
import accountPerformance from './accountPerformance'
import apiKeyModelPolicy from './apiKeyModelPolicy'
import lottery from './lottery'
import accountTestTiming from './accountTestTiming'
import openaiAuth from './openaiAuth'
import upstreamEntities from './upstreamEntities'
import channelConfig from './channelConfig'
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
  mediaGeneration,
  profitOps,
  controlledExperiments,
  usageDiscount: {
    viewYesterday: "查看昨日排名",
    rankSummary: '分组 #{group} · 我的排名 #{rank} · 我的消费 N = {amount} 账面 USD', relativeHint: '展开仅展示匿名消费区间，N 是我的消费。',
    privateTitle: '用户隐私视图（模拟）', view: '查看此人视角', baseline: '我的昨日消费：N = {n} 账面 USD',
    privateNote: '仅展示本人金额。其他人不显示身份，只显示相对 N 的区间；不足 5 名或本人没有可用基准时不展示他人。此预览不是已发放权益。',
    relative: '相对消费', mine: '我 · N',
    bands: { lt_half: '< 0.5 × N', half_to_one: '0.5 至 <1 × N', one_to_two: '1 至 <2 × N', two_to_five: '2 至 <5 × N', five_plus: '≥ 5 × N' },
    title: "用量优惠",
    off: "未启动 · 只读预览",
    scope: "适合按用量结算的下游中转站，不适合按合同定价的企业站。仅试算昨日个人钱包实扣（北京时间），不会发放优惠或更改账单。",
    group: "参与分组",
    minimum: "最低实扣（账面 USD）",
    top: "取前 N 名",
    cap: "最大减免（%）",
    loading: "正在读取回执…",
    preview: "预览昨日",
    error: "读取失败，请检查分组和门槛后重试。",
    receipts: "钱包扣款回执",
    metrics: "分组 #{group}：已证实扣款 {paid} 笔，待扣 {pending} 笔，正报价无实扣凭证 {missing} 笔；绑定账号有配置成本 {known}/{total}。",
    caveat: "毛实扣不是冲正后净额。曲线按普通 Token 组价试算，采购配置不是经核准地板。冲正、测试流量及请求价卡适用性未核实，所有结果均不可发布。— 表示无手动值或不能给出更低估价。",
    empty: "无人达到本次门槛。",
    rank: "排名",
    user: "用户 ID",
    spend: "毛实扣",
    discount: "目标减免",
    manual: "手动倍率",
    estimate: "试算倍率",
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
  ...landing,
  ...common,
  ...dashboard,
  ...channelMonitorV2,
  ...channelMonitorV3,
  ...supportTickets,
  ...batchImage,
  admin,
  ...misc,
}
