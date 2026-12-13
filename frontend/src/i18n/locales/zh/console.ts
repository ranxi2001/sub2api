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
    roomSummary: '榜首可分配倍率差：{room}',
    algorithm: "优惠曲线",
    reciprocal: "分段倒数（默认）",
    linear: "分段线性",
    margin: "可用差额分配比例（%）",
    saveDraft: "保存分组草稿",
    draftSaved: "草稿已保存，未启动优惠。",
    draftFailed: "未能保存。请重新读取草稿再编辑。",
    reloadDraft: "重新读取草稿",
    distribution: "昨日消费分布",
    topBand: "约在前 {percent}%",
    lowSpend: "较低消费",
    highSpend: "较高消费",
    chartLegend: "柱：人数分布 · 高亮：我的位置 · 点线：优惠档位走势（示意）",
    chartAlt: "从低到高共 {total} 档，我在第 {bin} 档。",
    viewYesterday: "查看昨日排名",
    rankSummary: '分组 #{group} · 我的昨日排名：第 {rank} 名',
    rateHint: '分组专属倍率可在 API 密钥页查看。',
    costSummary: '分组最高账号成本倍率：{floor} · 第一名专属倍率试算：{first}',
    privateNote: '模拟视角只显示本人名次和可用的匿名分布图，不代表权益已发放。',
    privateTitle: '用户视角（模拟）', view: '查看此人视角',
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
