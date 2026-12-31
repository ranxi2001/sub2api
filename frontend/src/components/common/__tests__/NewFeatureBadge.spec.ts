import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it } from 'vitest'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import NewFeatureBadge from '../NewFeatureBadge.vue'
import zhCommon from '@/i18n/locales/zh/common'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'

describe('NewFeatureBadge', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
  })

  function mountBadge(userId = 41) {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: zhCommon } })
    return mount(NewFeatureBadge, {
      props: { noticeId: 'protocol-switches', userId },
      global: { plugins: [i18n, createPinia()] },
    })
  }


  it.each([
    ['Weekly priority', NEW_FEATURE_NOTICES.weeklyPriority],
    ['Balance gifts', NEW_FEATURE_NOTICES.giftCredits],
    ['Web chat workspace', NEW_FEATURE_NOTICES.webChat],
    ['Settings field search', NEW_FEATURE_NOTICES.settingsFieldSearch],
    ['Account probe monitor', NEW_FEATURE_NOTICES.accountProbeMonitor],
    ['Anthropic Beta allowlists', NEW_FEATURE_NOTICES.betaPolicyAllowlists],
    ['Pelican self tests', NEW_FEATURE_NOTICES.pelicanSelfTests],
    ['Channel funds ledger', NEW_FEATURE_NOTICES.fundsLedger],
    ['User recharge records', NEW_FEATURE_NOTICES.userRechargeRecords],
    ['Channel cost records', NEW_FEATURE_NOTICES.channelCostRecords],
    ['Global model price catalog', NEW_FEATURE_NOTICES.globalPriceCatalog],
    ['Public transit export', NEW_FEATURE_NOTICES.publicTransit],
    ['Codex video reads', NEW_FEATURE_NOTICES.codexVideoReadBridge],
    ['Codex auto audio', NEW_FEATURE_NOTICES.codexVideoAutoAudio],
    ['Codex video audio', NEW_FEATURE_NOTICES.codexVideoReadAudio],
    ['company teams and white label subsites', NEW_FEATURE_NOTICES.companyCollaboration],
    ['subsite owner console', NEW_FEATURE_NOTICES.subsiteConsole],
    ['subsite owner announcements', NEW_FEATURE_NOTICES.subsiteAnnouncements],
    ['Announcement subsite audience', NEW_FEATURE_NOTICES.announcementSubsites],
    ["Ollama Cloud", NEW_FEATURE_NOTICES.ollamaCloudPlatform],
    ["Composite account pool", NEW_FEATURE_NOTICES.compositeAccountPool],
    ["Codex compression", NEW_FEATURE_NOTICES.codexRequestCompression],
    ['QQ Connect login', NEW_FEATURE_NOTICES.qqConnectLogin],
    ['upstream declared rate guard', NEW_FEATURE_NOTICES.upstreamCostGuard],
    ['upstream balance recovery', NEW_FEATURE_NOTICES.upstreamBalanceRecovery],
    ['customer theme presets', NEW_FEATURE_NOTICES.customerThemes],
    ['moderation excluded accounts', NEW_FEATURE_NOTICES.moderationExcludedAccounts],
    ['Codex hidden automatic modes', NEW_FEATURE_NOTICES.codexHiddenAutoModes],
    ['account scheduling thresholds', NEW_FEATURE_NOTICES.accountSchedulingThresholds],
    ['error request insights', NEW_FEATURE_NOTICES.errorRequestInsights],
    ['operations error report details', NEW_FEATURE_NOTICES.opsErrorReportDetails],
    ['non-streaming group protection', NEW_FEATURE_NOTICES.groupNonStreamAntiDistillation],
    ['Resend email provider', NEW_FEATURE_NOTICES.resendEmailProvider],
    ['channelResponseModel', NEW_FEATURE_NOTICES.channelResponseModel],
    ['accountUpstreamErrors', NEW_FEATURE_NOTICES.accountUpstreamErrors],
    ['proxyExitObservation', NEW_FEATURE_NOTICES.proxyExitObservation],
    ['nativeIpv6', NEW_FEATURE_NOTICES.nativeIpv6],
    ['usageUsernameColumn', NEW_FEATURE_NOTICES.usageUsernameColumn],
    ['managementMCP', NEW_FEATURE_NOTICES.managementMCP],
    ['OAuth applications', NEW_FEATURE_NOTICES.oauthApplications],
    ['OAuth application icons', NEW_FEATURE_NOTICES.oauthAppIcons],
    ['imageSafetyRecords', NEW_FEATURE_NOTICES.imageSafetyRecords],
    ['API key multi-group site policy', NEW_FEATURE_NOTICES.apiKeyMultiGroupPolicy],
    ['admin key full access', NEW_FEATURE_NOTICES.adminKeyFullAccess],
    ['cross-platform gateway accounts', NEW_FEATURE_NOTICES.crossPlatformGatewayAccounts],
    ['model plaza currency', NEW_FEATURE_NOTICES.modelPlazaCurrency],
    ['model plaza version selector', NEW_FEATURE_NOTICES.modelPlazaMode],
    ['model plaza group performance', NEW_FEATURE_NOTICES.modelPlazaPerformance],
    ['image usage billing', NEW_FEATURE_NOTICES.imageUsageBilling],
    ['channel UltraFast pricing', NEW_FEATURE_NOTICES.channelUltrafastPricing],
    ['user live load', NEW_FEATURE_NOTICES.userLiveLoad],
    ['usage records API', NEW_FEATURE_NOTICES.usageRecordsApi],
    ['Free UltraFast', NEW_FEATURE_NOTICES.groupFreeUltrafast],
    ['OAuth-only forced Fast / UltraFast', NEW_FEATURE_NOTICES.groupForcedTierOAuthOnly],
    ['force UltraFast', NEW_FEATURE_NOTICES.groupForceUltrafast],
    ['OpenAI native HTTP routing', NEW_FEATURE_NOTICES.openaiFollowInbound],
    ['OpenAI WebSocket adaptive ingress', NEW_FEATURE_NOTICES.openaiWebSocketIngress],
    ['Azure response headers', NEW_FEATURE_NOTICES.openaiAzureResponseHeaders],
    ['Strict Images responses', NEW_FEATURE_NOTICES.openaiImagesNormalizeResponse],
    ['passthrough model filter', NEW_FEATURE_NOTICES.passthroughModelFilter],
    ['Vertex multi-region', NEW_FEATURE_NOTICES.vertexMultiRegion],
    ['OpenAI Videos', NEW_FEATURE_NOTICES.openaiVideos],
    ['API key video read', NEW_FEATURE_NOTICES.apiKeyVideoRead],
    ['recovering catalog edits after a revision conflict', NEW_FEATURE_NOTICES.pricingDraftRecovery],
    ['8K image pricing', NEW_FEATURE_NOTICES.geminiImage8kPricing],
    ['SearchApi provider', NEW_FEATURE_NOTICES.searchApiProvider],
    ['Rolling restart', NEW_FEATURE_NOTICES.rollingRestart],
    ['BPS account search', NEW_FEATURE_NOTICES.bpsAccountSearch],
    ['mature providers', NEW_FEATURE_NOTICES.matureProviders],
    ['provider shared concurrency', NEW_FEATURE_NOTICES.providerSharedConcurrency],
    ['provider key import', NEW_FEATURE_NOTICES.matureProviderImport],
    ['QQ community', NEW_FEATURE_NOTICES.qqCommunity],
    ['QQ reward coupons', NEW_FEATURE_NOTICES.qqRewardCoupons],
    ['moderation upstream scope', NEW_FEATURE_NOTICES.moderationUpstreamAccountScope],
    ['admin error platform', NEW_FEATURE_NOTICES.adminErrorPlatform],
    ['admin usage platform', NEW_FEATURE_NOTICES.adminUsagePlatform],
    ['user ID copy', NEW_FEATURE_NOTICES.userIdCopy],
    ['Antigravity usage query', NEW_FEATURE_NOTICES.antigravityUsageQuery],
    ['account operations multiple recipients', NEW_FEATURE_NOTICES.accountOpsMultipleEmails],
    ['channel wallet and official account overview', NEW_FEATURE_NOTICES.channelBalanceOverview],
    ['account operations provider balance', NEW_FEATURE_NOTICES.accountOpsProviderBalance],
    ['account operations OAuth lifecycle', NEW_FEATURE_NOTICES.accountOpsOAuthLifecycle],
    ['account balance notification', NEW_FEATURE_NOTICES.accountOpsBalanceNotification],
    ['OpenAI cache write TTL', NEW_FEATURE_NOTICES.openaiCacheWriteTTL12h],
    ['model whitelist sync', NEW_FEATURE_NOTICES.modelWhitelistAutoSync],
    ['native Catfk recharge', NEW_FEATURE_NOTICES.catfkRecharge],
    ['EasyPay refund code', NEW_FEATURE_NOTICES.easyPayRefundSuccessCode],
    ['payment provider fees', NEW_FEATURE_NOTICES.paymentProviderFees],
    ['settings save dock', NEW_FEATURE_NOTICES.settingsSaveDock],
    ['VIP automatic credit email', NEW_FEATURE_NOTICES.vipAutoCreditEmail],
    ['priority account performance', NEW_FEATURE_NOTICES.priorityAccountPerformance],
    ['priority cache weight', NEW_FEATURE_NOTICES.priorityCacheWeight],
    ['priority performance scope', NEW_FEATURE_NOTICES.priorityPerformanceScope],
    ['dashboard account concurrency', NEW_FEATURE_NOTICES.dashboardAccountConcurrency],
    ['key risk', NEW_FEATURE_NOTICES.keyRisk],
    ['key source restrictions', NEW_FEATURE_NOTICES.keyRiskSources],
    ['API key usage dates', NEW_FEATURE_NOTICES.apiKeyUsageDateRange],
    ['pricing transfer', NEW_FEATURE_NOTICES.channelPricingTransfer],
    ['stream event timing', NEW_FEATURE_NOTICES.streamFirstEventTiming],
    ['Mistral budget usage', NEW_FEATURE_NOTICES.mistralBudgetUsage],
    ['Qwen platform', NEW_FEATURE_NOTICES.qwenPlatform],
    ['image header timeout groups', NEW_FEATURE_NOTICES.openaiImageHeaderTimeoutGroups],
    ['request failover', NEW_FEATURE_NOTICES.requestFailover],
    ['provider profit reconciliation', NEW_FEATURE_NOTICES.providerProfit],
    ['profit operations time ranges', NEW_FEATURE_NOTICES.profitOperationsTimeRanges],
    ['quality retest rest', NEW_FEATURE_NOTICES.qualityRetestRest],
    ['OAuth 401 quality cleanup', NEW_FEATURE_NOTICES.qualityOAuth401Cleanup],
    ['Ciallo manual greeting test', NEW_FEATURE_NOTICES.ciallo],
    ['AI operations proposal cancellation', NEW_FEATURE_NOTICES.aiOpsProposalCancel],
    ['400 encrypted history recovery', NEW_FEATURE_NOTICES.openai400OmitEncryptedHistory],
    ['OpenAI reasoning.id preservation', NEW_FEATURE_NOTICES.openaiPreserveReasoningID],
    ['managed IP whitelist', NEW_FEATURE_NOTICES.ipRiskManagedWhitelist],
    ['IP access records tab', NEW_FEATURE_NOTICES.ipRiskAccessRecords],
    ['team workspace', NEW_FEATURE_NOTICES.teamWorkspace],
    ['team member policy', NEW_FEATURE_NOTICES.teamMemberPolicy],
    ['team access requests', NEW_FEATURE_NOTICES.teamRequests],
    ['team activity', NEW_FEATURE_NOTICES.teamActivity],
    ['pricing one model across groups', NEW_FEATURE_NOTICES.groupModelPricing],
    ['reviewing group price changes', NEW_FEATURE_NOTICES.groupPriceReview],
    ['team reporting', NEW_FEATURE_NOTICES.teamReports],
    ['team deposit review', NEW_FEATURE_NOTICES.teamDepositReview],
  ])('keeps %s dismissal shared and persistent across feature announcements', async (_feature, noticeId) => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const store = useNewFeatureNoticeStore()
    const oldId = noticeId === NEW_FEATURE_NOTICES.oauthAppIcons
      ? NEW_FEATURE_NOTICES.oauthApplications : NEW_FEATURE_NOTICES.vipAutoCredit
    store.dismiss(41, oldId)
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: zhCommon } })
    const badge = () => mount(NewFeatureBadge, {
      props: { noticeId, userId: 41 }, global: { plugins: [pinia, i18n] },
    })
    const first = badge()
    const second = badge()
    expect(first.find('button').exists()).toBe(true)
    await first.get('button').trigger('click')
    expect(second.find('button').exists()).toBe(false)
    first.unmount()
    second.unmount()
    setActivePinia(createPinia())
    const reloaded = useNewFeatureNoticeStore()
    expect(reloaded.isDismissed(41, noticeId)).toBe(true)
    expect(reloaded.isDismissed(41, oldId)).toBe(true)
    expect(reloaded.isDismissed(41, 'future-feature-C')).toBe(false)
  })

  it('hides a shared notice for the current admin when clicked', async () => {
    const wrapper = mountBadge()
    expect(wrapper.get('[data-testid="new-feature-badge"]').text()).toBe('新功能')

    await wrapper.get('[data-testid="new-feature-badge"]').trigger('click')

    expect(wrapper.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    expect(useNewFeatureNoticeStore().isDismissed(41, 'protocol-switches')).toBe(true)
    expect(mountBadge().find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    expect(mountBadge(42).find('[data-testid="new-feature-badge"]').exists()).toBe(true)
  })
})
