.PHONY: build build-backend build-frontend test test-backend test-frontend test-frontend-critical

FRONTEND_CRITICAL_VITEST := \
	src/components/common/__tests__/VersionBadge.lifecycle.spec.ts \
	src/stores/__tests__/newFeatureNotices.spec.ts \
	src/components/account/__tests__/UpstreamCostGuardCard.spec.ts \
	src/components/admin/operations/__tests__/AccountOpsBalanceStatus.spec.ts \
	src/api/__tests__/admin.accountOps.spec.ts \
	src/views/admin/__tests__/AccountOpsView.spec.ts \
	src/components/account/__tests__/AccountTodayStatsCell.spec.ts \
	src/components/account/__tests__/UsageProgressBar.spec.ts \
	src/components/admin/account/__tests__/AccountStatsModal.spec.ts \
	src/components/auth/__tests__/PendingOAuthCreateAccountForm.spec.ts \
	src/components/common/__tests__/HelpTooltip.spec.ts \
	src/components/common/__tests__/ProxySelector.accountCount.spec.ts \
	src/router/__tests__/mcp-route.spec.ts \
	src/utils/__tests__/accountUsageRefresh.spec.ts \
	src/utils/__tests__/featureFlags.spec.ts \
	src/views/admin/__tests__/AccountsView.priorityColumn.spec.ts \
	src/views/admin/__tests__/AccountsView.schedulerScore.spec.ts \
	src/views/admin/__tests__/AccountsView.selectAllResults.spec.ts \
	src/views/admin/__tests__/AccountsView.sparkShadow.spec.ts \
	src/views/admin/__tests__/AccountsView.usageWindowsHint.spec.ts \
	src/views/admin/__tests__/ChannelsView.exposeResponseModel.spec.ts \
	src/views/auth/__tests__/MCPLoginRedirect.spec.ts \
	src/views/auth/__tests__/MCPOAuthAuthorizeView.spec.ts \
	src/views/user/__tests__/MCPView.spec.ts \
	src/components/settings/ModelPlazaCurrencySettings.spec.ts \
	src/utils/__tests__/plazaCurrency.spec.ts \
	src/utils/__tests__/plazaPriceMultipliers.spec.ts \
	src/components/modelPlaza/__tests__/ModelPlazaContent.currency.spec.ts \
	src/components/modelPlaza/__tests__/PlazaModelPricingTable.spec.ts \
	src/components/modelPlaza/__tests__/PlazaModelPricingTable.video.spec.ts \
	src/components/modelPlaza/__tests__/PlazaGroupSection.spec.ts \
	src/components/common/__tests__/Select.spec.ts \
	src/components/account/__tests__/AccountUsageCell.spec.ts \
	src/views/admin/__tests__/ChannelsView.bedrockCompat.spec.ts \
	src/views/admin/__tests__/ChannelsView.ultrafastPricing.spec.ts \
	src/views/admin/__tests__/GroupsView.codexManifest.spec.ts \
	src/views/admin/__tests__/GroupsView.openaiForcedTier.spec.ts \
	src/views/admin/__tests__/groupsOpenAIFast.spec.ts \
	src/views/admin/__tests__/UsersView.spec.ts \
	src/components/user/__tests__/UserLiveUsageCell.spec.ts \
	src/components/common/__tests__/NewFeatureBadge.spec.ts \
	src/components/admin/settings/__tests__/AdminAccessKeysSettings.spec.ts \
	src/components/admin/group/__tests__/GroupAntiDistillationSettings.spec.ts \
	src/views/admin/__tests__/ChannelsView.modelSync.spec.ts \
	src/views/admin/__tests__/ChannelsView.webSearchEmulation.spec.ts \
	src/views/admin/__tests__/channelPricingTransfer.spec.ts \
	src/views/admin/__tests__/channelPricingBundle.spec.ts \
	src/views/admin/__tests__/ChannelsView.pricingTransfer.spec.ts \
	src/components/admin/channel/__tests__/BulkEditChannelDialog.spec.ts \
	src/components/keys/__tests__/UseKeyModal.spec.ts \
	src/utils/__tests__/codexQuickConfig.spec.ts \
	src/utils/__tests__/ccswitchImport.spec.ts \
	src/components/settings/SmartOpsSidebarSettings.spec.ts \
	src/utils/__tests__/smartOpsSidebar.spec.ts \
	src/components/admin/user/__tests__/UserAutoCreditModal.spec.ts \
	src/components/admin/user/__tests__/UserBalanceHistoryModal.spec.ts \
	src/components/common/__tests__/VipAutoCreditNotice.spec.ts \
	src/components/admin/user/__tests__/ApiKeyModelPolicyDialog.spec.ts \
	src/components/admin/user/__tests__/ApiKeyModelPolicyNotices.spec.ts \
	src/components/account/__tests__/OpenAIAuthConnections.spec.ts \
	src/views/admin/__tests__/RiskControlView.spec.ts \
	src/i18n/__tests__/riskControlLocales.spec.ts \
	src/components/common/__tests__/PlatformTypeBadge.openaiPlans.spec.ts \
	src/components/common/__tests__/PlatformTypeBadge.grok.spec.ts \
	src/views/admin/__tests__/AutoConfigView.spec.ts \
	src/views/admin/__tests__/OAuthDegradationActions.spec.ts \
	src/utils/__tests__/openaiTwoFAAdmission.spec.ts \
	src/components/admin/account/__tests__/BulkExport2FADialog.spec.ts \
	src/components/admin/account/__tests__/AccountBulkActionsBar.spec.ts \
	src/components/admin/account/__tests__/AccountTableFilters.spec.ts \
	src/features/security-penalties/__tests__/SecurityRecords.spec.ts \
	src/views/user/__tests__/ProfileView.spec.ts \
	src/components/account/__tests__/SIWCAccountSettings.spec.ts \
	src/api/admin/__tests__/modelTrace.spec.ts \
	src/components/admin/account/__tests__/ModelTracePanel.spec.ts \
	src/components/admin/account/__tests__/IQTestModal.modelTrace.spec.ts \
	src/components/admin/account/__tests__/IQTestModal.spec.ts \
	src/components/admin/account/__tests__/PelicanPromptMode.spec.ts \
	src/utils/__tests__/pelicanQuestionRound.spec.ts \
	src/components/admin/account/__tests__/PelicanTestFields.spec.ts \
	src/components/admin/account/__tests__/PelicanRecordsDashboard.spec.ts \
	src/api/admin/__tests__/scheduledTests.spec.ts \
	src/features/ip-risk/__tests__/IPRiskSettings.spec.ts \
	src/components/account/__tests__/OpenAISessionExportDialog.spec.ts \
	src/components/admin/account/__tests__/AccountActionMenu.spark_shadow.spec.ts \
	src/api/__tests__/groupCacheTest.spec.ts \
	src/views/admin/__tests__/GroupCacheTestView.spec.ts \
	src/components/account/__tests__/OpenAIRequestTimezoneField.spec.ts \
	src/views/admin/ops/__tests__/TokenGuardV2View.spec.ts \
	src/components/admin/operations/__tests__/OpenAIReloginSettings.spec.ts \
	src/api/admin/__tests__/openaiRelogin.spec.ts \
	src/features/channel-monitor-v2/__tests__/MonitorCandySettings.spec.ts \
	src/features/channel-monitor-v2/__tests__/MonitorStatusCards.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorCards.spec.ts \
	src/features/channel-monitor-v3/__tests__/monitorV3.spec.ts \
	src/features/channel-monitor-v3/__tests__/StatusPage.spec.ts \
	src/features/channel-monitor-v3/__tests__/V3SettingsPanel.spec.ts \
	src/features/channel-monitor-v3/__tests__/IdleProbeSettings.spec.ts \
	src/features/support-tickets/__tests__/supportTickets.spec.ts \
	src/features/support-tickets/__tests__/TicketComponents.spec.ts \
	src/views/user/__tests__/SupportTicketsViews.spec.ts \
	src/views/admin/__tests__/SupportTicketsAdmin.spec.ts \
	src/stores/__tests__/supportTickets.spec.ts \
	src/views/admin/__tests__/ChannelMonitorView.modeSwitch.spec.ts \
	src/views/admin/__tests__/AccountQualityView.spec.ts \
	src/views/admin/__tests__/AccountsView.lite.spec.ts \
	src/api/__tests__/admin.accounts.upstreamBillingProbe.spec.ts \
	src/views/admin/__tests__/AccountsView.bulkEdit.spec.ts \
	src/views/admin/__tests__/AccountsView.batchWhitelist.spec.ts \
	src/views/admin/__tests__/AccountsView.declarationRefresh.spec.ts \
	src/views/admin/__tests__/AccountsView.newAPIConfig.spec.ts \
	src/utils/__tests__/accountUpstreamModelAutoSync.spec.ts \
	src/utils/__tests__/qualityRulePatch.spec.ts \
	src/components/admin/operations/__tests__/QualityOwnershipReview.spec.ts \
	src/utils/__tests__/accountAutoBPS.spec.ts \
	src/components/admin/operations/__tests__/QualityProbeSchedule.spec.ts \
	src/components/admin/operations/__tests__/SmartOpsNav.spec.ts \
	src/components/layout/__tests__/AppSidebar.spec.ts \
	src/components/layout/__tests__/CustomerNavigation.spec.ts \
	src/components/layout/__tests__/CustomerSidebarSummary.spec.ts \
	src/components/layout/__tests__/AppHeader.spec.ts \
	src/components/account/__tests__/CreateAccountModal.autoBPS.spec.ts \
	src/components/account/__tests__/EditAccountModal.autoBPS.spec.ts \
	src/stores/__tests__/accountQuality.spec.ts \
	src/api/__tests__/observerUsage.spec.ts \
	src/components/settings/ErrorRequestSettings.spec.ts \
	src/components/admin/usage/__tests__/ErrorRequestInsights.spec.ts \
	src/views/admin/ops/utils/__tests__/opsErrorReportLink.spec.ts \
	src/router/__tests__/ops-error-report-link.spec.ts \
	src/views/auth/__tests__/LoginView.spec.ts \
	src/views/admin/__tests__/UsageView.spec.ts \
	src/components/common/__tests__/DateRangePicker.rolling24h.spec.ts \
	src/components/common/__tests__/DateRangePicker.spec.ts \
	src/components/common/__tests__/DateRangePicker.dismiss.spec.ts \
	src/components/common/__tests__/DateRangePicker.midnight.spec.ts \
	src/components/admin/usage/__tests__/UsageStatsCards.spec.ts \
	src/components/admin/usage/__tests__/UsageCleanupDialog.spec.ts \
	src/components/usage/__tests__/UsageApiGuide.spec.ts \
	src/views/user/__tests__/UsageView.spec.ts \
	src/views/user/__tests__/UsageEntryView.spec.ts \
	src/components/admin/usage/__tests__/UsageFilters.spec.ts \
	src/components/admin/usage/__tests__/UsageTable.spec.ts \
	src/views/user/__tests__/PelicanShowcaseView.spec.ts \
	src/utils/__tests__/usageTps.spec.ts \
	src/utils/__tests__/usageCacheRate.spec.ts \
	src/utils/__tests__/usageRate.spec.ts \
	src/components/charts/__tests__/TokenUsageTrend.spec.ts \
	src/views/admin/ops/components/__tests__/OpsErrorDetailModal.spec.ts \
	src/router/__tests__/feature-access.spec.ts \
	src/api/admin/__tests__/requestCaptures.spec.ts \
	src/views/admin/__tests__/RequestCaptureView.spec.ts \
	src/stores/__tests__/adminSettings.retry.spec.ts \
	src/i18n/__tests__/localeKeyCompleteness.spec.ts \
	src/api/__tests__/client.spec.ts \
	src/api/__tests__/keys.spec.ts \
	src/api/__tests__/tokenRefresh.spec.ts \
	src/api/__tests__/keys.bulkUpdate.spec.ts \
	src/composables/__tests__/useModelWhitelist.spec.ts \
	src/components/account/__tests__/ModelWhitelistSelector.spec.ts \
	src/components/account/__tests__/UpstreamBillingRateCell.spec.ts \
	src/components/account/__tests__/NewAPIUpstreamConfigDialog.spec.ts \
	src/components/account/__tests__/OpenAIReferralCell.spec.ts \
	src/components/account/__tests__/OpenAIReferralCell.transport.spec.ts \
	src/components/account/__tests__/OpenAIQuotaResetCell.spark_shadow.spec.ts \
	src/components/account/__tests__/ExcelBPS403Badge.spec.ts \
	src/components/account/__tests__/BatchUpstreamWhitelist.spec.ts \
	src/components/account/__tests__/BulkEditAccountModal.spec.ts \
	src/constants/__tests__/platforms.spec.ts \
	src/components/account/__tests__/credentialsBuilder.platformCatalog.spec.ts \
	src/components/account/__tests__/CNProviderQuotaCell.spec.ts \
	src/components/account/__tests__/CreateAccountModal.spec.ts \
	src/components/account/__tests__/EditAccountModal.spec.ts \
	src/components/account/__tests__/accountRpm.spec.ts \
	src/components/account/__tests__/credentialsBuilder.spec.ts \
	src/components/account/__tests__/OpenCodeGoProtocolRulesEditor.spec.ts \
	src/components/keys/__tests__/BulkEditKeysModal.spec.ts \
	src/components/admin/user/__tests__/UserPlatformQuotaModal.spec.ts \
	src/components/admin/user/__tests__/UserEditModal.spec.ts \
	src/components/admin/moderation/__tests__/ModerationUsers.spec.ts \
	src/components/admin/moderation/__tests__/ModerationUserQuickEnable.spec.ts \
	src/api/__tests__/admin.users.spec.ts \
	src/views/user/__tests__/KeysView.spec.ts \
	src/api/__tests__/usage.apiKeysRange.spec.ts \
	src/api/__tests__/channelMonitorV2.spec.ts \
	src/views/auth/__tests__/LinuxDoCallbackView.spec.ts \
	src/views/auth/__tests__/WechatCallbackView.spec.ts \
	src/views/user/__tests__/PaymentView.spec.ts \
	src/views/user/__tests__/CatfkRechargeView.spec.ts \
	src/views/user/__tests__/PaymentResultView.spec.ts \
	src/views/admin/orders/__tests__/AdminOrdersView.recoveryReview.spec.ts \
	src/views/user/__tests__/ChannelStatusView.mode.spec.ts \
	src/components/user/UserAutoCredit.spec.ts \
	src/views/user/__tests__/RedeemView.spec.ts \
	src/components/user/profile/__tests__/ProfileInfoCard.spec.ts \
	src/components/settings/ServerlessSettings.spec.ts \
	src/components/settings/AccountPerformanceSettings.spec.ts \
	src/components/account/__tests__/AccountPerformanceCell.spec.ts \
	src/components/account/__tests__/AccountPerformanceDialog.spec.ts \
	src/api/__tests__/admin.accounts.performance.spec.ts \
	src/components/user/profile/__tests__/ProfileIdentityBindingsSection.spec.ts \
	src/views/admin/__tests__/SettingsView.spec.ts \
	src/views/admin/settings/MihomoSettings.spec.ts \
	src/views/admin/settings/MihomoCountryFilter.spec.ts \
	src/features/channel-monitor-v2/__tests__/designSystem.structure.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorFormat.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorZoom.spec.ts \
	src/components/admin/channel/__tests__/PricingEntryCard.modelDefaultPrice.spec.ts

# 一键编译前后端
build: build-frontend
	@$(MAKE) build-backend BUILD_FLAGS="-tags embed"

# 编译后端（复用 backend/Makefile）
build-backend:
	@$(MAKE) -C backend build

# 编译前端（需要已安装依赖）
build-frontend:
	@pnpm --dir frontend run build
	@bash deploy/web-chat/build.sh backend/internal/web/dist/chat

# 运行测试（后端 + 前端）
test: test-backend test-frontend

test-backend:
	@$(MAKE) -C backend test

test-frontend:
	@pnpm --dir frontend run lint:check
	@pnpm --dir frontend run typecheck
	@pnpm --dir frontend exec vitest run --maxWorkers=2 --minWorkers=1

FRONTEND_CRITICAL_VITEST += src/views/user/__tests__/BinancePaymentView.spec.ts src/components/payment/__tests__/binanceNotices.spec.ts

FRONTEND_CRITICAL_VITEST += src/composables/__tests__/useCustomerSummary.spec.ts src/composables/__tests__/useDashboardRequest.spec.ts

# Issue #1177: permanent coverage formerly selected by the archived UI workflows.
FRONTEND_CRITICAL_VITEST += \
	src/components/admin/theme/__tests__/ThemeCustomizer.spec.ts \
	src/components/charts/__tests__/ModelDistributionChart.spec.ts \
	src/components/common/__tests__/BaseDialog.escape.spec.ts \
	src/components/common/__tests__/BaseDialog.ids.spec.ts \
	src/components/common/__tests__/BaseDialog.keyboard.spec.ts \
	src/components/common/__tests__/BaseDialog.scrollLock.spec.ts \
	src/components/common/__tests__/BaseDialog.spec.ts \
	src/components/common/__tests__/DataTable.spec.ts \
	src/components/common/__tests__/LocaleSwitcher.spec.ts \
	src/components/common/__tests__/SearchInput.spec.ts \
	src/components/common/__tests__/Select.ime.spec.ts \
	src/components/common/__tests__/Select.keyboard.spec.ts \
	src/components/common/__tests__/Select.searchHighlight.spec.ts \
	src/components/layout/__tests__/ThemePicker.spec.ts \
	src/components/user/__tests__/UsageTroubleshooting.spec.ts \
	src/components/user/__tests__/UserErrorDetailModal.spec.ts \
	src/components/user/__tests__/UserErrorTransport.spec.ts \
	src/components/user/dashboard/__tests__/UserDashboardStats.spec.ts \
	src/components/user/dashboard/__tests__/signal-dashboard.spec.ts \
	src/composables/__tests__/useSiteTheme.spec.ts \
	src/composables/__tests__/useThemeChartColors.spec.ts \
	src/i18n/__tests__/ipGeoLocales.spec.ts \
	src/i18n/__tests__/localeScopes.spec.ts \
	src/i18n/__tests__/localesMessageCompile.spec.ts \
	src/i18n/__tests__/localesNoKeyCollision.spec.ts \
	src/i18n/__tests__/openaiFastPolicyLocales.spec.ts \
	src/i18n/__tests__/opsLocaleKeys.spec.ts \
	src/i18n/__tests__/translationHtmlSecurity.spec.ts \
	src/i18n/__tests__/usageServiceTierLocales.spec.ts \
	src/i18n/__tests__/wsModeLocaleDesc.spec.ts \
	src/theme/__tests__/palettes.spec.ts \
	src/utils/__tests__/errorBadges.spec.ts \
	src/utils/__tests__/settingsSearch.spec.ts \
	src/views/user/__tests__/BillingView.spec.ts \
	src/views/user/__tests__/ConnectHubView.spec.ts \
	src/views/user/__tests__/UserOrdersView.filters.spec.ts \
	src/views/user/__tests__/stripeLazyLoading.spec.ts

test-frontend-critical:
	@pnpm --dir frontend exec vitest run $(FRONTEND_CRITICAL_VITEST) src/components/admin/usage/__tests__/UsageConnections.spec.ts

FRONTEND_CRITICAL_VITEST += src/views/user/__tests__/OKXPaymentView.spec.ts src/components/payment/__tests__/okxNotices.spec.ts
