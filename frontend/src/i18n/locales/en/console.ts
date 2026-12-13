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
    simpleMode: "This personal wallet discount preview is unavailable in simple mode.",
    algorithm: "Discount curve",
    reciprocal: "Piecewise reciprocal (default)",
    linear: "Piecewise linear",
    saveDraft: "Save global settings",
    draftSaved: "Draft saved. Discounts are not enabled.",
    draftFailed: "Could not save. Reload the draft before editing again.",
    reloadDraft: "Reload draft",
    distribution: "Yesterday’s spending distribution",
    topBand: "Around the top {percent}%",
    lowSpend: "Lower spend",
    highSpend: "Higher spend",
    chartLegend: "Bars: payer distribution · Highlight: your band · Line & dots: indicative benefit levels",
    chartAlt: "Your band is {bin} of {total}, from lower to higher spend.",
    viewYesterday: "View yesterday's ranking",
    rankSummary: 'My site-wide rank yesterday: #{rank}',
    rateHint: 'See your group-specific rates on the API Keys page.',
    privateNote: 'Personal rank and an anonymous distribution when enough data is available. No benefit has been issued.',
    privateTitle: 'Simulated user view', view: 'Preview as viewer',
    title: "Usage discounts",
    off: "Disabled · read-only preview",
    scope: "For downstream API resellers, not contract-priced enterprise sites. Configure once globally; ranking merges yesterday’s personal wallet debits (Beijing time) across all groups, and each group is priced from its own cost floor. No grants or billing changes.",
    minimum: "Minimum debit (ledger USD)",
    top: "Top N",
    cap: "First-place gross-margin rate reduction (%)",
    loading: "Reading receipts…",
    preview: "Preview yesterday",
    error: "Could not load preview. Check the inputs and retry.",
    receipts: "Wallet debit receipts",
    metrics: "Site-wide: {paid} confirmed debits, {pending} pending, {missing} positive quotes without debit proof, {payers} payers yesterday.",
    caveat: "Gross debit is not net of reversals. Estimates use the ordinary group price and configured procurement costs, not a verified floor. Reversals, test traffic and price-card applicability are unverified; no grants can be issued. A dash means no manual override or no lower estimate.",
    empty: "No payer reached this threshold.",
    rank: "Rank",
    user: "User ID",
    spend: "Yesterday site-wide gross debit",
    discount: "Relative margin reduction",
    manual: "Manual rate",
    estimate: "Estimated rate",
    groupRates: "Per-group estimates",
    groupRate: "Group rate",
    floor: "Cost floor",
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
