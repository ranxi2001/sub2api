//go:build wireinject
// +build wireinject

package main

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/requestcapture"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/qqbot"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	"github.com/Wei-Shaw/sub2api/internal/server"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/serverless"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/google/wire"
	"github.com/redis/go-redis/v9"
)

type AppLifecycle struct {
	// StopBackground stops periodic schedulers and queue consumers immediately when
	// a retiring worker begins draining, while keeping request-serving dependencies
	// (DB, Redis, usage/billing worker pools, audit sinks) alive until all streams end.
	StopBackground func()
	Cleanup        func()
}

type Application struct {
	ServerLifecycle *server.Lifecycle
	Lifecycle       *AppLifecycle
	Server          *http.Server
	PromptAudit     *securityaudit.PromptService
	PluginManager   *service.PluginManager
	Cleanup         func()
}

func initializeApplication(buildInfo handler.BuildInfo) (*Application, error) {
	wire.Build(
		// Infrastructure layer ProviderSets
		config.ProviderSet,
		serverless.NewGeoJSResolver,
		wire.Bind(new(serverless.CountryResolver), new(*serverless.GeoJSResolver)),

		// Business layer ProviderSets
		repository.ProviderSet,
		service.ProviderSet,
		securityaudit.ProviderSet,
		payment.ProviderSet,
		middleware.ProviderSet,
		handler.ProviderSet,

		// Server layer ProviderSet
		server.ProviderSet,

		// Privacy client factory for OpenAI training opt-out
		providePrivacyClientFactory,

		// BuildInfo provider
		provideServiceBuildInfo,
		providePluginHostInfo,

		// Lifecycle and cleanup function providers
		provideAppLifecycle,
		provideCleanup,

		// Application struct
		wire.Struct(new(Application), "Server", "PromptAudit", "PluginManager", "ServerLifecycle", "Lifecycle", "Cleanup"),
	)
	return nil, nil
}

func providePrivacyClientFactory() service.PrivacyClientFactory {
	return repository.CreatePrivacyReqClient
}

func provideServiceBuildInfo(buildInfo handler.BuildInfo) service.BuildInfo {
	return service.BuildInfo{
		Version:   buildInfo.Version,
		BuildType: buildInfo.BuildType,
	}
}

func providePluginHostInfo(buildInfo handler.BuildInfo) service.PluginHostInfo {
	return service.PluginHostInfo{
		Version:   buildInfo.Version,
		BuildType: buildInfo.BuildType,
	}
}

func provideCleanupFromLifecycle(lifecycle *AppLifecycle) func() {
	if lifecycle == nil || lifecycle.Cleanup == nil {
		return func() {}
	}
	return lifecycle.Cleanup
}

func provideCleanup(
	providerChannels *admin.ChannelHandler,
	qqBot *qqbot.Service,
	autoCreditEmail *service.AutoCreditEmailWorker,
	cfg *config.Config,
	requestCaptures *requestcapture.Manager,
	entClient *ent.Client,
	rdb *redis.Client,
	opsMetricsCollector *service.OpsMetricsCollector,
	opsAggregation *service.OpsAggregationService,
	opsAlertEvaluator *service.OpsAlertEvaluatorService,
	opsCleanup *service.OpsCleanupService,
	opsScheduledReport *service.OpsScheduledReportService,
	opsSystemLogSink *service.OpsSystemLogSink,
	opsService *service.OpsService,
	opsIngressReject *service.OpsIngressRejectAggregator,
	apiKeyService *service.APIKeyService,
	concurrencyService *service.ConcurrencyService,
	authCacheInvalidationWorker *service.AuthCacheInvalidationWorker,
	schedulerSnapshot *service.SchedulerSnapshotService,
	tokenRefresh *service.TokenRefreshService,
	accountExpiry *service.AccountExpiryService,
	cnProviderBalanceCheck *service.CNProviderBalanceCheckService,
	codexVersionSync *service.OpenAICodexVersionSyncService,
	claudeCodeVersionSync *service.ClaudeCodeVersionSyncService,
	proxyExpiry *service.ProxyExpiryService,
	subscriptionExpiry *service.SubscriptionExpiryService,
	usageCleanup *service.UsageCleanupService,
	idempotencyCleanup *service.IdempotencyCleanupService,
	geminiCachedContent *service.GeminiCachedContentService,
	batchImageCleanup *service.BatchImageCleanupService,
	batchImageWorker *service.BatchImageWorkerRuntime,
	pricing *service.PricingService,
	emailQueue *service.EmailQueueService,
	billingCache *service.BillingCacheService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	usageBillingLanes *service.UsageBillingLaneCombiner,
	subscriptionService *service.SubscriptionService,
	oauth *service.OAuthService,
	openaiOAuth *service.OpenAIOAuthService,
	geminiOAuth *service.GeminiOAuthService,
	antigravityOAuth *service.AntigravityOAuthService,
	grokOAuth *service.GrokOAuthService,
	openAIGateway *service.OpenAIGatewayService,
	scheduledTestRunner *service.ScheduledTestRunnerService,
	controlledExperiment *service.ControlledExperimentService,
	accountOps *service.AccountOpsService,
	accountPerformance *service.AccountPerformanceService,
	openAIRelogin *service.OpenAIReloginService,
	accountTokenGuardV2 *service.AccountTokenGuardV2Service,
	backupSvc *service.BackupService,
	paymentOrderExpiry *service.PaymentOrderExpiryService,
	channelMonitorRunner *service.ChannelMonitorRunner,
	channelMonitorV2Aggregator *service.ChannelMonitorV2Aggregator,
	channelMonitorV3Prober *service.ChannelMonitorV3Prober,
	quotaFlusher *service.UserPlatformQuotaUsageFlusher,
	upstreamBillingProbe *service.UpstreamBillingProbeService,
	ollamaCloudUsage *service.OllamaCloudUsageService,
	opencodeGoUsage *service.OpenCodeGoUsageService,
	auditLog *service.AuditLogService,
	openAIAutoReset *service.OpenAIQuotaAutoResetService,
	promptAudit *securityaudit.PromptService,
	pluginManager *service.PluginManager,
	cyberModeration *service.ContentModerationService,
) func() {
	if openAIGateway != nil {
		openAIGateway.StartBPSWarmPool()
		if cfg.RunsBackgroundJobs() {
			openAIGateway.StartBPS403Recovery()
		}
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if openAIGateway != nil {
			stopCtx, stopCancel := context.WithTimeout(ctx, 5*time.Second)
			err := stopRegionalFunds(stopCtx, openAIGateway.RegionalFundsReadiness())
			stopCancel()
			if err != nil {
				log.Printf("[Cleanup] Funds join failed; dependencies retained: %v", err)
				return
			}
		}

		type cleanupStep struct {
			name string
			fn   func() error
		}

		// 应用层清理步骤可并行执行，基础设施资源（Redis/Ent）最后按顺序关闭。
		parallelSteps := []cleanupStep{
			{"AutoCreditEmailWorker", func() error { autoCreditEmail.Stop(); return nil }},
			{"BPSWarmPool", func() error {
				if openAIGateway != nil {
					openAIGateway.StopBPS403Recovery()
					openAIGateway.StopBPSWarmPool()
				}
				return nil
			}},
			{"OpenAIReloginService", func() error {
				if openAIRelogin != nil {
					openAIRelogin.Stop()
				}
				return nil
			}},
			{"PluginManager", func() error {
				if pluginManager != nil {
					pluginManager.Stop()
				}
				return nil
			}},
			{"OpenAIQuotaAutoResetService", func() error {
				if openAIAutoReset != nil {
					openAIAutoReset.Stop()
				}
				return nil
			}},
			{"OpsIngressRejectAggregator", func() error {
				if opsIngressReject != nil {
					opsIngressReject.Stop()
				}
				return nil
			}},
			{"AuthCacheInvalidationWorker", func() error {
				if authCacheInvalidationWorker != nil {
					authCacheInvalidationWorker.Stop()
				}
				return nil
			}},
			{"AuthCacheInvalidationSubscriber", func() error {
				if apiKeyService != nil {
					apiKeyService.StopAuthCacheInvalidationSubscriber()
				}
				return nil
			}},
			{"OpsRuntimeSettingsRefresh", func() error {
				if opsService != nil {
					opsService.StopRuntimeSettingsRefresh()
				}
				return nil
			}},
			{"APIKeyQueueWaiters", func() error {
				if concurrencyService != nil {
					concurrencyService.StopAPIKeyQueue()
				}
				return nil
			}},
			{"CyberEvidence", func() error {
				if cyberModeration != nil && cyberModeration.CyberEvidence() != nil {
					cyberModeration.CyberEvidence().Close()
				}
				return nil
			}},
			{"PromptAuditService", func() error {
				if promptAudit != nil {
					return promptAudit.Shutdown(ctx)
				}
				return nil
			}},
			{"OpsScheduledReportService", func() error {
				if opsScheduledReport != nil {
					opsScheduledReport.Stop()
				}
				return nil
			}},
			{"RequestCapture", func() error { requestCaptures.Close(); return nil }},
			{"OpsCleanupService", func() error {
				if opsCleanup != nil {
					opsCleanup.Stop()
				}
				return nil
			}},
			{"OpsSystemLogSink", func() error {
				if opsSystemLogSink != nil {
					opsSystemLogSink.Stop()
				}
				return nil
			}},
			{"MatureProviderRefresh", func() error {
				if providerChannels != nil {
					providerChannels.StopMatureProviderRefresh()
				}
				return nil
			}},
			{"QQBotService", func() error {
				if qqBot != nil {
					qqBot.Stop()
				}
				return nil
			}},
			{"AuditLogService", func() error {
				if auditLog != nil {
					auditLog.Stop()
				}
				return nil
			}},
			{"OpsAlertEvaluatorService", func() error {
				if opsAlertEvaluator != nil {
					opsAlertEvaluator.Stop()
				}
				return nil
			}},
			{"OpsAggregationService", func() error {
				if opsAggregation != nil {
					opsAggregation.Stop()
				}
				return nil
			}},
			{"OpsMetricsCollector", func() error {
				if opsMetricsCollector != nil {
					opsMetricsCollector.Stop()
				}
				return nil
			}},
			{"SchedulerSnapshotService", func() error {
				if schedulerSnapshot != nil {
					schedulerSnapshot.Stop()
				}
				return nil
			}},
			{"UsageCleanupService", func() error {
				if usageCleanup != nil {
					usageCleanup.Stop()
				}
				return nil
			}},
			{"IdempotencyCleanupService", func() error {
				if idempotencyCleanup != nil {
					idempotencyCleanup.Stop()
				}
				return nil
			}},
			{"GeminiCachedContentService", func() error {
				if geminiCachedContent != nil {
					geminiCachedContent.Stop()
				}
				return nil
			}},
			{"BatchImageCleanupService", func() error {
				if batchImageCleanup != nil {
					batchImageCleanup.Stop()
				}
				return nil
			}},
			{"BatchImageWorkerRuntime", func() error {
				if batchImageWorker != nil {
					batchImageWorker.Stop()
				}
				return nil
			}},
			{"TokenRefreshService", func() error {
				tokenRefresh.Stop()
				return nil
			}},
			{"AccountExpiryService", func() error {
				accountExpiry.Stop()
				return nil
			}},
			{"CNProviderBalanceCheckService", func() error {
				if cnProviderBalanceCheck != nil {
					cnProviderBalanceCheck.Stop()
				}
				return nil
			}},
			{"OpenAICodexVersionSyncService", func() error {
				codexVersionSync.Stop()
				return nil
			}},
			{"ClaudeCodeVersionSyncService", func() error {
				claudeCodeVersionSync.Stop()
				return nil
			}},
			{"ProxyExpiryService", func() error {
				proxyExpiry.Stop()
				return nil
			}},
			{"SubscriptionExpiryService", func() error {
				subscriptionExpiry.Stop()
				return nil
			}},
			{"SubscriptionService", func() error {
				if subscriptionService != nil {
					subscriptionService.Stop()
				}
				return nil
			}},
			{"PricingService", func() error {
				pricing.Stop()
				return nil
			}},
			{"EmailQueueService", func() error {
				emailQueue.Stop()
				return nil
			}},
			{"BillingCacheService", func() error {
				billingCache.Stop()
				return nil
			}},
			{"UsageRecordWorkerPool", func() error {
				if usageRecordWorkerPool != nil {
					usageRecordWorkerPool.Stop()
				}
				return nil
			}},
			{"UsageBillingLaneCombiner", func() error {
				usageBillingLanes.Stop()
				return nil
			}},
			{"OAuthService", func() error {
				oauth.Stop()
				return nil
			}},
			{"OpenAIOAuthService", func() error {
				openaiOAuth.Stop()
				return nil
			}},
			{"GeminiOAuthService", func() error {
				geminiOAuth.Stop()
				return nil
			}},
			{"AntigravityOAuthService", func() error {
				antigravityOAuth.Stop()
				return nil
			}},
			{"GrokOAuthService", func() error {
				if grokOAuth != nil {
					grokOAuth.Stop()
				}
				return nil
			}},
			{"ExcelBPSImages", func() error {
				return openAIGateway.CloseExcelBPSImages()
			}},
			{"OpenAIWSPool", func() error {
				if openAIGateway != nil {
					openAIGateway.CloseOpenAIWSPool()
				}
				return nil
			}},
			{"OpenAICodexTicketHarvester", func() error {
				if openAIGateway != nil {
					openAIGateway.StopOpenAICodexTicketHarvester()
				}
				return nil
			}},
			{"AccountPerformanceService", func() error { accountPerformance.Stop(); return nil }},
			{"AccountOpsService", func() error {
				if accountOps != nil {
					accountOps.Stop()
				}
				return nil
			}},
			{"AccountTokenGuardV2Service", func() error {
				if accountTokenGuardV2 != nil {
					accountTokenGuardV2.Stop()
				}
				return nil
			}},
			{"ScheduledTestRunnerService", func() error {
				if controlledExperiment != nil {
					controlledExperiment.Stop()
				}
				if scheduledTestRunner != nil {
					scheduledTestRunner.Stop()
				}
				return nil
			}},
			{"BackupService", func() error {
				if backupSvc != nil {
					backupSvc.Stop()
				}
				return nil
			}},
			{"PaymentOrderExpiryService", func() error {
				if paymentOrderExpiry != nil {
					paymentOrderExpiry.Stop()
				}
				return nil
			}},
			{"ChannelMonitorV2Aggregator", func() error {
				if channelMonitorV2Aggregator != nil {
					channelMonitorV2Aggregator.Stop()
				}
				return nil
			}},
			{"ChannelMonitorV3Prober", func() error {
				if channelMonitorV3Prober != nil {
					channelMonitorV3Prober.Stop()
				}
				return nil
			}},
			{"ChannelMonitorRunner", func() error {
				if channelMonitorRunner != nil {
					channelMonitorRunner.Stop()
				}
				return nil
			}},
			{"UserPlatformQuotaUsageFlusher", func() error {
				if quotaFlusher != nil {
					quotaFlusher.Stop()
				}
				return nil
			}},
			{"UpstreamBillingProbeService", func() error {
				if upstreamBillingProbe != nil {
					upstreamBillingProbe.Stop()
				}
				return nil
			}},
			{"OllamaCloudUsageService", func() error {
				if ollamaCloudUsage != nil {
					ollamaCloudUsage.Stop()
				}
				return nil
			}},
			{"OpenCodeGoUsageService", func() error {
				if opencodeGoUsage != nil {
					opencodeGoUsage.Stop()
				}
				return nil
			}},
		}

		infraSteps := []cleanupStep{
			{"Redis", func() error {
				if rdb == nil {
					return nil
				}
				return rdb.Close()
			}},
			{"Ent", func() error {
				if entClient == nil {
					return nil
				}
				return entClient.Close()
			}},
		}

		runParallel := func(steps []cleanupStep) {
			var wg sync.WaitGroup
			for i := range steps {
				step := steps[i]
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := step.fn(); err != nil {
						log.Printf("[Cleanup] %s failed: %v", step.name, err)
						return
					}
					log.Printf("[Cleanup] %s succeeded", step.name)
				}()
			}
			wg.Wait()
		}

		runSequential := func(steps []cleanupStep) {
			for i := range steps {
				step := steps[i]
				if err := step.fn(); err != nil {
					log.Printf("[Cleanup] %s failed: %v", step.name, err)
					continue
				}
				log.Printf("[Cleanup] %s succeeded", step.name)
			}
		}

		runParallel(parallelSteps)
		runSequential(infraSteps)

		select {
		case <-ctx.Done():
			log.Printf("[Cleanup] Warning: cleanup timed out after 10 seconds")
		default:
			log.Printf("[Cleanup] All cleanup steps completed")
		}
	}
 }

func provideAppLifecycle(
	entClient *ent.Client,
	rdb *redis.Client,
	opsMetricsCollector *service.OpsMetricsCollector,
	opsAggregation *service.OpsAggregationService,
	opsAlertEvaluator *service.OpsAlertEvaluatorService,
	opsCleanup *service.OpsCleanupService,
	opsScheduledReport *service.OpsScheduledReportService,
	opsSystemLogSink *service.OpsSystemLogSink,
	opsService *service.OpsService,
	opsIngressReject *service.OpsIngressRejectAggregator,
	apiKeyService *service.APIKeyService,
	authCacheInvalidationWorker *service.AuthCacheInvalidationWorker,
	schedulerSnapshot *service.SchedulerSnapshotService,
	tokenRefresh *service.TokenRefreshService,
	accountExpiry *service.AccountExpiryService,
	cnProviderBalanceCheck *service.CNProviderBalanceCheckService,
	codexVersionSync *service.OpenAICodexVersionSyncService,
	claudeCodeVersionSync *service.ClaudeCodeVersionSyncService,
	proxyExpiry *service.ProxyExpiryService,
	subscriptionExpiry *service.SubscriptionExpiryService,
	usageCleanup *service.UsageCleanupService,
	idempotencyCleanup *service.IdempotencyCleanupService,
	geminiCachedContent *service.GeminiCachedContentService,
	batchImageCleanup *service.BatchImageCleanupService,
	batchImageWorker *service.BatchImageWorkerRuntime,
	pricing *service.PricingService,
	emailQueue *service.EmailQueueService,
	billingCache *service.BillingCacheService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	usageBillingLanes *service.UsageBillingLaneCombiner,
	balanceNotify *service.BalanceNotifyService,
	digestSessions *service.DigestSessionStore,
	subscriptionService *service.SubscriptionService,
	oauth *service.OAuthService,
	openaiOAuth *service.OpenAIOAuthService,
	geminiOAuth *service.GeminiOAuthService,
	antigravityOAuth *service.AntigravityOAuthService,
	grokOAuth *service.GrokOAuthService,
	openAIGateway *service.OpenAIGatewayService,
	scheduledTestRunner *service.ScheduledTestRunnerService,
	controlledExperiment *service.ControlledExperimentService,
	accountOps *service.AccountOpsService,
	accountPerformance *service.AccountPerformanceService,
	openAIRelogin *service.OpenAIReloginService,
	accountTokenGuardV2 *service.AccountTokenGuardV2Service,
	backupSvc *service.BackupService,
	paymentOrderExpiry *service.PaymentOrderExpiryService,
	channelMonitorRunner *service.ChannelMonitorRunner,
	channelMonitorV2Aggregator *service.ChannelMonitorV2Aggregator,
	channelMonitorV3Prober *service.ChannelMonitorV3Prober,
	quotaFlusher *service.UserPlatformQuotaUsageFlusher,
	upstreamBillingProbe *service.UpstreamBillingProbeService,
	ollamaCloudUsage *service.OllamaCloudUsageService,
	opencodeGoUsage *service.OpenCodeGoUsageService,
	auditLog *service.AuditLogService,
	openAIAutoReset *service.OpenAIQuotaAutoResetService,
	promptAudit *securityaudit.PromptService,
	pluginManager *service.PluginManager,
) *AppLifecycle {
	if openAIGateway != nil {
		openAIGateway.StartBPSWarmPool()
		openAIGateway.StartBPS403Recovery()
	}
	type cleanupStep struct {
		name string
		fn   func() error
	}

	runParallel := func(steps []cleanupStep) {
		var wg sync.WaitGroup
		for i := range steps {
			step := steps[i]
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := step.fn(); err != nil {
					log.Printf("[Cleanup] %s failed: %v", step.name, err)
					return
				}
				log.Printf("[Cleanup] %s succeeded", step.name)
			}()
		}
		wg.Wait()
	}

	// Background schedulers & queue consumers that should stop as soon as a
	// retiring worker begins draining (guarded by bgStopOnce so they never run twice).
	backgroundSteps := []cleanupStep{
		{"BPSWarmPool", func() error {
			if openAIGateway != nil {
				openAIGateway.StopBPS403Recovery()
				openAIGateway.StopBPSWarmPool()
			}
			return nil
		}},
		{"OpenAIReloginService", func() error {
			if openAIRelogin != nil {
				openAIRelogin.Stop()
			}
			return nil
		}},
		{"AccountPerformanceService", func() error {
			if accountPerformance != nil {
				accountPerformance.Stop()
			}
			return nil
		}},
		{"AccountOpsService", func() error {
			if accountOps != nil {
				accountOps.Stop()
			}
			return nil
		}},
		{"AccountTokenGuardV2Service", func() error {
			if accountTokenGuardV2 != nil {
				accountTokenGuardV2.Stop()
			}
			return nil
		}},
		{"ControlledExperimentService", func() error {
			if controlledExperiment != nil {
				controlledExperiment.Stop()
			}
			return nil
		}},
		{"OpenAIQuotaAutoResetService", func() error {
			if openAIAutoReset != nil {
				openAIAutoReset.Stop()
			}
			return nil
		}},
		{"OpsScheduledReportService", func() error {
			if opsScheduledReport != nil {
				opsScheduledReport.Stop()
			}
			return nil
		}},
		{"OpsCleanupService", func() error {
			if opsCleanup != nil {
				opsCleanup.Stop()
			}
			return nil
		}},
		{"OpsAlertEvaluatorService", func() error {
			if opsAlertEvaluator != nil {
				opsAlertEvaluator.Stop()
			}
			return nil
		}},
		{"OpsAggregationService", func() error {
			if opsAggregation != nil {
				opsAggregation.Stop()
			}
			return nil
		}},
		{"UsageCleanupService", func() error {
			if usageCleanup != nil {
				usageCleanup.Stop()
			}
			return nil
		}},
		{"IdempotencyCleanupService", func() error {
			if idempotencyCleanup != nil {
				idempotencyCleanup.Stop()
			}
			return nil
		}},
		{"BatchImageCleanupService", func() error {
			if batchImageCleanup != nil {
				batchImageCleanup.Stop()
			}
			return nil
		}},
		{"BatchImageWorkerRuntime", func() error {
			if batchImageWorker != nil {
				batchImageWorker.Stop()
			}
			return nil
		}},
		{"AccountExpiryService", func() error {
			if accountExpiry != nil {
				accountExpiry.Stop()
			}
			return nil
		}},
		{"CNProviderBalanceCheckService", func() error {
			if cnProviderBalanceCheck != nil {
				cnProviderBalanceCheck.Stop()
			}
			return nil
		}},
		{"OpenAICodexVersionSyncService", func() error {
			if codexVersionSync != nil {
				codexVersionSync.Stop()
			}
			return nil
		}},
		{"ClaudeCodeVersionSyncService", func() error {
			if claudeCodeVersionSync != nil {
				claudeCodeVersionSync.Stop()
			}
			return nil
		}},
		{"ProxyExpiryService", func() error {
			if proxyExpiry != nil {
				proxyExpiry.Stop()
			}
			return nil
		}},
		{"SubscriptionExpiryService", func() error {
			if subscriptionExpiry != nil {
				subscriptionExpiry.Stop()
			}
			return nil
		}},
		{"ScheduledTestRunnerService", func() error {
			if scheduledTestRunner != nil {
				scheduledTestRunner.Stop()
			}
			return nil
		}},
		{"BackupService", func() error {
			if backupSvc != nil {
				backupSvc.Stop()
			}
			return nil
		}},
		{"PaymentOrderExpiryService", func() error {
			if paymentOrderExpiry != nil {
				paymentOrderExpiry.Stop()
			}
			return nil
		}},
		{"ChannelMonitorV2Aggregator", func() error {
			if channelMonitorV2Aggregator != nil {
				channelMonitorV2Aggregator.Stop()
			}
			return nil
		}},
		{"ChannelMonitorV3Prober", func() error {
			if channelMonitorV3Prober != nil {
				channelMonitorV3Prober.Stop()
			}
			return nil
		}},
		{"ChannelMonitorRunner", func() error {
			if channelMonitorRunner != nil {
				channelMonitorRunner.Stop()
			}
			return nil
		}},
		{"UpstreamBillingProbeService", func() error {
			if upstreamBillingProbe != nil {
				upstreamBillingProbe.Stop()
			}
			return nil
		}},
		{"OllamaCloudUsageService", func() error {
			if ollamaCloudUsage != nil {
				ollamaCloudUsage.Stop()
			}
			return nil
		}},
		{"OpenCodeGoUsageService", func() error {
			if opencodeGoUsage != nil {
				opencodeGoUsage.Stop()
			}
			return nil
		}},
	}

	var bgStopOnce sync.Once
	stopBackground := func() {
		bgStopOnce.Do(func() {
			runParallel(backgroundSteps)
		})
	}

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			stopBackground()

			// Request-serving support services are kept alive during drain and stopped here.
			requestSupportSteps := []cleanupStep{
				{"DigestSessionStore", func() error {
					if digestSessions != nil {
						digestSessions.Close()
					}
					return nil
				}},
				{"BalanceNotifyService", func() error {
					if balanceNotify != nil {
						balanceNotify.Stop()
					}
					return nil
				}},
				{"PluginManager", func() error {
					if pluginManager != nil {
						pluginManager.Stop()
					}
					return nil
				}},
				{"OpsIngressRejectAggregator", func() error {
					if opsIngressReject != nil {
						opsIngressReject.Stop()
					}
					return nil
				}},
				{"AuthCacheInvalidationWorker", func() error {
					if authCacheInvalidationWorker != nil {
						authCacheInvalidationWorker.Stop()
					}
					return nil
				}},
				{"AuthCacheInvalidationSubscriber", func() error {
					if apiKeyService != nil {
						apiKeyService.StopAuthCacheInvalidationSubscriber()
					}
					return nil
				}},
				{"OpsRuntimeSettingsRefresh", func() error {
					if opsService != nil {
						opsService.StopRuntimeSettingsRefresh()
					}
					return nil
				}},
				{"PromptAuditService", func() error {
					if promptAudit != nil {
						return promptAudit.Shutdown(ctx)
					}
					return nil
				}},
				{"OpsSystemLogSink", func() error {
					if opsSystemLogSink != nil {
						opsSystemLogSink.Stop()
					}
					return nil
				}},
				{"AuditLogService", func() error {
					if auditLog != nil {
						auditLog.Stop()
					}
					return nil
				}},
				{"OpsMetricsCollector", func() error {
					if opsMetricsCollector != nil {
						opsMetricsCollector.Stop()
					}
					return nil
				}},
				{"SchedulerSnapshotService", func() error {
					if schedulerSnapshot != nil {
						schedulerSnapshot.Stop()
					}
					return nil
				}},
				{"GeminiCachedContentService", func() error {
					if geminiCachedContent != nil {
						geminiCachedContent.Stop()
					}
					return nil
				}},
				{"TokenRefreshService", func() error {
					if tokenRefresh != nil {
						tokenRefresh.Stop()
					}
					return nil
				}},
				{"SubscriptionService", func() error {
					if subscriptionService != nil {
						subscriptionService.Stop()
					}
					return nil
				}},
				{"PricingService", func() error {
					if pricing != nil {
						pricing.Stop()
					}
					return nil
				}},
				{"EmailQueueService", func() error {
					if emailQueue != nil {
						emailQueue.Stop()
					}
					return nil
				}},
				{"BillingCacheService", func() error {
					if billingCache != nil {
						billingCache.Stop()
					}
					return nil
				}},
				{"UsageRecordWorkerPool", func() error {
					if usageRecordWorkerPool != nil {
						usageRecordWorkerPool.Stop()
					}
					return nil
				}},
				{"UsageBillingLaneCombiner", func() error {
					if usageBillingLanes != nil {
						usageBillingLanes.Stop()
					}
					return nil
				}},
				{"OAuthService", func() error {
					if oauth != nil {
						oauth.Stop()
					}
					return nil
				}},
				{"OpenAIOAuthService", func() error {
					if openaiOAuth != nil {
						openaiOAuth.Stop()
					}
					return nil
				}},
				{"GeminiOAuthService", func() error {
					if geminiOAuth != nil {
						geminiOAuth.Stop()
					}
					return nil
				}},
				{"AntigravityOAuthService", func() error {
					if antigravityOAuth != nil {
						antigravityOAuth.Stop()
					}
					return nil
				}},
				{"GrokOAuthService", func() error {
					if grokOAuth != nil {
						grokOAuth.Stop()
					}
					return nil
				}},
				{"OpenAIWSPool", func() error {
					if openAIGateway != nil {
						openAIGateway.CloseOpenAIWSPool()
					}
					return nil
				}},
				{"UserPlatformQuotaUsageFlusher", func() error {
					if quotaFlusher != nil {
						quotaFlusher.Stop()
					}
					return nil
				}},
			}

			infraSteps := []cleanupStep{
				{"Redis", func() error {
					if rdb == nil {
						return nil
					}
					return rdb.Close()
				}},
				{"Ent", func() error {
					if entClient == nil {
						return nil
					}
					return entClient.Close()
				}},
			}

			runSequential := func(steps []cleanupStep) {
				for i := range steps {
					step := steps[i]
					if err := step.fn(); err != nil {
						log.Printf("[Cleanup] %s failed: %v", step.name, err)
						continue
					}
					log.Printf("[Cleanup] %s succeeded", step.name)
				}
			}

			runParallel(requestSupportSteps)
			runSequential(infraSteps)

			select {
			case <-ctx.Done():
				log.Printf("[Cleanup] Warning: cleanup timed out after 10 seconds")
			default:
				log.Printf("[Cleanup] All cleanup steps completed")
			}
		})
	}

	return &AppLifecycle{
		StopBackground: stopBackground,
		Cleanup:        cleanup,
	}
}
