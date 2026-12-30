package service

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/cyberevidence"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/qualityqueue"
	"github.com/Wei-Shaw/sub2api/internal/pkg/redissession"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/google/wire"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// ProvideSupportTicketService builds the ticket service with its image
// attachment store rooted at the configured directory (#1418).
func ProvideSupportTicketService(repo SupportTicketRepository, settings *SettingService, cfg *config.Config, review *SupportTicketAIReviewService) *SupportTicketService {
	svc := NewSupportTicketService(repo, settings)
	svc.SetAttachmentStore(NewSupportTicketAttachmentStore(ResolveSupportTicketAttachmentsDir(cfg)))
	svc.SetAIReviewHook(review)
	return svc
}

func ProvideGrokOAuthService(proxyRepo ProxyRepository, oauthClient GrokOAuthClient, cfg *config.Config, redisClient *redis.Client) *GrokOAuthService {
	svc := NewGrokOAuthService(proxyRepo, oauthClient, cfg)
	// wire.go is depguard-exempt for redis; construct the Redis session store here.
	if redisClient != nil {
		svc = svc.WithSessionStore(xai.NewRedisSessionStore(redisClient))
	}
	return svc
}

// BuildInfo contains build information
type BuildInfo struct {
	Version   string
	BuildType string
}

// ProvidePricingService creates and initializes PricingService
func ProvidePricingService(cfg *config.Config, remoteClient PricingRemoteClient, db *sql.DB) (*PricingService, error) {
	svc := NewPricingService(cfg, remoteClient)
	svc.catalog.db = db
	if err := svc.refreshPriceCatalog(context.Background()); err != nil {
		return nil, err
	}
	if err := svc.refreshBenchmarks(context.Background()); err != nil {
		println("[Service] Warning: Benchmark snapshot load failed:", err.Error())
	}
	if err := svc.Initialize(); err != nil {
		// Pricing service initialization failure should not block startup, use fallback prices
		println("[Service] Warning: Pricing service initialization failed:", err.Error())
	}
	svc.startPriceCatalogWorker()
	return svc, nil
}

// ProvideUpdateService creates UpdateService with BuildInfo
func ProvideUpdateService(cache UpdateCache, githubClient GitHubReleaseClient, buildInfo BuildInfo) *UpdateService {
	return NewUpdateService(cache, githubClient, buildInfo.Version, buildInfo.BuildType)
}

// ProvideEmailQueueService creates EmailQueueService with default worker count
func ProvideEmailQueueService(emailService *EmailService) *EmailQueueService {
	return NewEmailQueueService(emailService, 3)
}

func ProvideAutoCreditEmailWorker(repo AutoCreditEmailOutboxRepository, mail *NotificationEmailService, cfg *config.Config) *AutoCreditEmailWorker {
	w := NewAutoCreditEmailWorker(repo, mail)
	startBackgroundService(cfg, w)
	return w
}

// ProvideAuthService wires the optional captcha providers into AuthService while
// keeping NewAuthService's public constructor compatible with existing tests.
func ProvideAuthService(
	entClient *dbent.Client,
	userRepo UserRepository,
	redeemRepo RedeemCodeRepository,
	refreshTokenCache RefreshTokenCache,
	cfg *config.Config,
	settingService *SettingService,
	emailService *EmailService,
	turnstileService *TurnstileService,
	tencentCaptchaService *TencentCaptchaService,
	aliyunCaptchaService *AliyunCaptchaService,
	emailQueueService *EmailQueueService,
	promoService *PromoService,
	defaultSubAssigner DefaultSubscriptionAssigner,
	affiliateService *AffiliateService,
	userPlatformQuotaRepo UserPlatformQuotaRepository,
	lottery *LotteryService,
	mcpOAuthService *MCPOAuthService,
	subsiteService *SubsiteService,
) *AuthService {
	svc := NewAuthService(
		entClient,
		userRepo,
		redeemRepo,
		refreshTokenCache,
		cfg,
		settingService,
		emailService,
		turnstileService,
		emailQueueService,
		promoService,
		defaultSubAssigner,
		affiliateService,
		userPlatformQuotaRepo,
	)
	svc.SetTencentCaptchaService(tencentCaptchaService)
	svc.SetAliyunCaptchaService(aliyunCaptchaService)
	svc.lottery = lottery
	if mcpOAuthService != nil {
		svc.SetMCPGrantRevoker(mcpOAuthService)
	}
	// Subsite openings reuse the platform captcha verifier.
	subsiteService.SetCaptchaVerifier(svc)
	return svc
}

// ProvideOAuthRefreshAPI creates OAuthRefreshAPI with the default lock TTL.
func ProvideOAuthRefreshAPI(accountRepo AccountRepository, tokenCache GeminiTokenCache) *OAuthRefreshAPI {
	return NewOAuthRefreshAPI(accountRepo, tokenCache)
}

func ProvideBatchImageModelPricingResolver(resolver *ModelPricingResolver) *BatchImageModelPricingResolver {
	return &BatchImageModelPricingResolver{Resolver: resolver}
}

func ProvideBatchImageCleanupService(repo BatchImageRepository, accountRepo AccountRepository, cfg *config.Config) *BatchImageCleanupService {
	svc := NewBatchImageCleanupService(repo, accountRepo, cfg)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideOpenAIOAuthService creates OpenAIOAuthService with privacy/account enrichment support.
func ProvideOpenAIOAuthService(
	proxyRepo ProxyRepository,
	oauthClient OpenAIOAuthClient,
	privacyClientFactory PrivacyClientFactory,
	cfg *config.Config,
) *OpenAIOAuthService {
	svc := NewOpenAIOAuthService(proxyRepo, oauthClient)
	svc.SetPrivacyClientFactory(privacyClientFactory)
	return svc
}

// ProvideOpenAIOAuthReauthService wires the durable mailbox/task flow while
// keeping the pure HTTP protocol runner in a separately run worker process.
func ProvideOpenAIOAuthReauthService(
	repo OpenAIOAuthReauthRepository,
	sessionExportRepo OpenAISessionExportRepository,
	adminService AdminService,
	accountRepo AccountRepository,
	openaiOAuthService *OpenAIOAuthService,
	secretEncryptor OpenAICredentialEncryptor,
	cfg *config.Config,
	tokenCacheInvalidator TokenCacheInvalidator,
	runtimeBlocker AccountRuntimeBlocker,
	buildInfo BuildInfo,
	settings SettingRepository,
	redisClient *redis.Client,
) *OpenAIOAuthReauthService {
	credentialUpdater, _ := accountRepo.(OpenAIOAuthReauthCredentialUpdater)
	svc := NewOpenAIOAuthReauthService(repo, adminService, credentialUpdater, openaiOAuthService, secretEncryptor, cfg != nil && cfg.Totp.EncryptionKeyConfigured, tokenCacheInvalidator, runtimeBlocker)
	if redisClient != nil {
		svc.siwcSessionStore = redissession.New(redisClient, siwcSessionPrefix, openai.SessionTTL)
	}
	svc.SetSessionExportRepository(sessionExportRepo)
	svc.settings = settings
	if admin, ok := adminService.(*adminServiceImpl); ok {
		admin.excelOAuthReauth = svc
	}
	svc.configureWorker(cfg, buildInfo)
	if gateway, ok := runtimeBlocker.(*OpenAIGatewayService); ok {
		gateway.excelOAuthReauth = svc
		if gateway.rateLimitService != nil {
			gateway.rateLimitService.openAITOTP429Rotator = svc
		}
	}
	return svc
}

// ProvideTokenRefreshService creates and starts TokenRefreshService
func ProvideTokenRefreshService(
	accountRepo AccountRepository,
	oauthService *OAuthService,
	openaiOAuthService *OpenAIOAuthService,
	geminiOAuthService *GeminiOAuthService,
	antigravityOAuthService *AntigravityOAuthService,
	grokOAuthService *GrokOAuthService,
	cacheInvalidator TokenCacheInvalidator,
	schedulerCache SchedulerCache,
	cfg *config.Config,
	tempUnschedCache TempUnschedCache,
	privacyClientFactory PrivacyClientFactory,
	proxyRepo ProxyRepository,
	refreshAPI *OAuthRefreshAPI,
	runtimeBlocker AccountRuntimeBlocker,
) *TokenRefreshService {
	svc := NewTokenRefreshService(accountRepo, oauthService, openaiOAuthService, geminiOAuthService, antigravityOAuthService, cacheInvalidator, schedulerCache, cfg, tempUnschedCache, grokOAuthService)
	// 注入 OpenAI privacy opt-out 依赖
	svc.SetPrivacyDeps(privacyClientFactory, proxyRepo)
	// 注入统一 OAuth 刷新 API（消除 TokenRefreshService 与 TokenProvider 之间的竞争条件）
	svc.SetRefreshAPI(refreshAPI)
	// 调用侧显式注入后台刷新策略，避免策略漂移
	svc.SetRefreshPolicy(DefaultBackgroundRefreshPolicy())
	svc.SetAccountRuntimeBlocker(runtimeBlocker)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideClaudeTokenProvider creates ClaudeTokenProvider with OAuthRefreshAPI injection
func ProvideClaudeTokenProvider(
	accountRepo AccountRepository,
	tokenCache GeminiTokenCache,
	oauthService *OAuthService,
	refreshAPI *OAuthRefreshAPI,
) *ClaudeTokenProvider {
	p := NewClaudeTokenProvider(accountRepo, tokenCache, oauthService)
	executor := NewClaudeTokenRefresher(oauthService)
	p.SetRefreshAPI(refreshAPI, executor)
	p.SetRefreshPolicy(ClaudeProviderRefreshPolicy())
	return p
}

// ProvideOpenAITokenProvider creates OpenAITokenProvider with OAuthRefreshAPI injection
func ProvideOpenAITokenProvider(
	accountRepo AccountRepository,
	tokenCache GeminiTokenCache,
	openaiOAuthService *OpenAIOAuthService,
	refreshAPI *OAuthRefreshAPI,
) *OpenAITokenProvider {
	p := NewOpenAITokenProvider(accountRepo, tokenCache, openaiOAuthService)
	executor := NewOpenAITokenRefresher(openaiOAuthService, accountRepo)
	p.SetRefreshAPI(refreshAPI, executor)
	p.SetRefreshPolicy(OpenAIProviderRefreshPolicy())
	return p
}

// ProvidePluginManager preserves account-directory wiring when regenerating Wire.
func ProvidePluginManager(repo PluginRepository, encryptor SecretEncryptor, cfg *config.Config, hostInfo PluginHostInfo, kvStore PluginKVStore, gateway *OpenAIGatewayService) *PluginManager {
	manager := NewPluginManager(repo, encryptor, cfg, hostInfo, kvStore)
	manager.SetAccountDirectory(gateway)
	return manager
}

// ProvideOpenAIQuotaService wires the OpenAI quota query/reset service.
// It depends on the OpenAI token provider for refreshed access tokens and the
// privacy client factory for the impersonated upstream HTTP client.
func ProvideOpenAIQuotaService(
	accountRepo AccountRepository,
	proxyRepo ProxyRepository,
	tokenProvider *OpenAITokenProvider,
	privacyClientFactory PrivacyClientFactory,
	referralClient OpenAIReferralClient,
	openAIGatewayService *OpenAIGatewayService,
) *OpenAIQuotaService {
	service := NewOpenAIQuotaService(accountRepo, proxyRepo, tokenProvider, privacyClientFactory, referralClient)
	service.agentIdentityWS = openAIGatewayService
	return service
}

// ProvideOpenAIQuotaAutoResetService 启动账号级自动用卡队列与补偿扫描。
func ProvideOpenAIQuotaAutoResetService(
	accountRepo AccountRepository,
	quotaService *OpenAIQuotaService,
	rateLimitService *RateLimitService,
	idempotency *IdempotencyCoordinator,
	audit *AuditLogService,
	settingService *SettingService,
	leaderLock LeaderLockCache,
	cfg *config.Config,
) *OpenAIQuotaAutoResetService {
	service := NewOpenAIQuotaAutoResetService(
		accountRepo,
		quotaService,
		rateLimitService,
		idempotency,
		audit,
		settingService,
		leaderLock,
	)
	startBackgroundService(cfg, service)
	return service
}

func ProvideAccountUsageService(
	accountRepo AccountRepository,
	usageLogRepo UsageLogRepository,
	usageFetcher ClaudeUsageFetcher,
	geminiQuotaService *GeminiQuotaService,
	antigravityQuotaFetcher *AntigravityQuotaFetcher,
	grokQuotaFetcher *GrokQuotaFetcher,
	grokQuotaService *GrokQuotaService,
	openAIQuotaService *OpenAIQuotaService,
	cache *UsageCache,
	identityCache IdentityCache,
	tlsFPProfileService *TLSFingerprintProfileService,
	openAIGatewayService *OpenAIGatewayService,
	opsService *OpsService,
) *AccountUsageService {
	service := NewAccountUsageService(
		accountRepo,
		usageLogRepo,
		usageFetcher,
		geminiQuotaService,
		antigravityQuotaFetcher,
		grokQuotaFetcher,
		grokQuotaService,
		openAIQuotaService,
		cache,
		identityCache,
		tlsFPProfileService,
	)
	service.agentIdentityWS = openAIGatewayService
	if opsService != nil {
		service.opsMonitoring = opsService
	}
	return service
}

func ProvideAccountTestService(
	accountRepo AccountRepository,
	pelicanBank PelicanQuestionBankRepository,
	geminiTokenProvider *GeminiTokenProvider,
	claudeTokenProvider *ClaudeTokenProvider,
	grokTokenProvider *GrokTokenProvider,
	antigravityGatewayService *AntigravityGatewayService,
	httpUpstream HTTPUpstream,
	cfg *config.Config,
	tlsFPProfileService *TLSFingerprintProfileService,
	openAIGatewayService *OpenAIGatewayService,
	settingService *SettingService,
	pluginManager *PluginManager,
) *AccountTestService {
	service := NewAccountTestService(
		accountRepo,
		geminiTokenProvider,
		claudeTokenProvider,
		grokTokenProvider,
		antigravityGatewayService,
		httpUpstream,
		cfg,
		tlsFPProfileService,
	)
	service.pelicanBank = pelicanBank
	service.agentIdentityWS = openAIGatewayService
	service.SetOpenAIGatewayService(openAIGatewayService)
	service.SetSettingService(settingService)
	service.SetPluginManager(pluginManager)
	openAIGatewayService.stopAstraSetup = service.startAstraAccountScheduling()
	return service
}

func ProvideGrokQuotaService(
	accountRepo AccountRepository,
	proxyRepo ProxyRepository,
	tokenProvider *GrokTokenProvider,
	httpUpstream HTTPUpstream,
	cfg *config.Config,
	usageLogRepo UsageLogRepository,
	settingService *SettingService,
) *GrokQuotaService {
	service := NewGrokQuotaService(accountRepo, proxyRepo, tokenProvider, httpUpstream, cfg, usageLogRepo)
	service.SetSettingService(settingService)
	return service
}

// ProvideCNProviderQuotaService 构造国产供应商 Coding Plan 额度探测服务。
func ProvideCNProviderQuotaService(
	accountRepo AccountRepository,
	proxyRepo ProxyRepository,
	httpUpstream HTTPUpstream,
	cfg *config.Config,
) *CNProviderQuotaService {
	return NewCNProviderQuotaService(accountRepo, proxyRepo, httpUpstream, cfg)
}

// ProvideCNProviderBalanceService 构造国产供应商余额探测服务。
func ProvideCNProviderBalanceService(
	accountRepo AccountRepository,
	proxyRepo ProxyRepository,
	httpUpstream HTTPUpstream,
	cfg *config.Config,
) *CNProviderBalanceService {
	return NewCNProviderBalanceService(accountRepo, proxyRepo, httpUpstream, cfg)
}

// ProvideCNProviderBalanceCheckService 构造并启动周期余额/额度检测任务。
// payg 账号探余额（低余额停调）；coding plan 账号探 5h/weekly 滚动窗口
// （落 extra 快照供调度阈值评估自动停调）。
// 间隔取自 gateway.cn_providers.balance_check_interval_minutes；<=0 或关闭时不启动。
func ProvideCNProviderBalanceCheckService(
	accountRepo AccountRepository,
	balanceService *CNProviderBalanceService,
	quotaService *CNProviderQuotaService,
	cfg *config.Config,
) *CNProviderBalanceCheckService {
	minutes := 10
	if cfg != nil && cfg.Gateway.CNProviders.BalanceCheckIntervalMinutes > 0 {
		minutes = cfg.Gateway.CNProviders.BalanceCheckIntervalMinutes
	}
	svc := NewCNProviderBalanceCheckService(accountRepo, balanceService, quotaService, cfg, time.Duration(minutes)*time.Minute)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideGeminiTokenProvider creates GeminiTokenProvider with OAuthRefreshAPI injection
func ProvideGeminiTokenProvider(
	accountRepo AccountRepository,
	tokenCache GeminiTokenCache,
	geminiOAuthService *GeminiOAuthService,
	refreshAPI *OAuthRefreshAPI,
) *GeminiTokenProvider {
	p := NewGeminiTokenProvider(accountRepo, tokenCache, geminiOAuthService)
	executor := NewGeminiTokenRefresher(geminiOAuthService)
	p.SetRefreshAPI(refreshAPI, executor)
	p.SetRefreshPolicy(GeminiProviderRefreshPolicy())
	return p
}

// ProvideAntigravityTokenProvider creates AntigravityTokenProvider with OAuthRefreshAPI injection
func ProvideAntigravityTokenProvider(
	accountRepo AccountRepository,
	tokenCache GeminiTokenCache,
	antigravityOAuthService *AntigravityOAuthService,
	refreshAPI *OAuthRefreshAPI,
	tempUnschedCache TempUnschedCache,
) *AntigravityTokenProvider {
	p := NewAntigravityTokenProvider(accountRepo, tokenCache, antigravityOAuthService)
	executor := NewAntigravityTokenRefresher(antigravityOAuthService)
	p.SetRefreshAPI(refreshAPI, executor)
	p.SetRefreshPolicy(AntigravityProviderRefreshPolicy())
	p.SetTempUnschedCache(tempUnschedCache)
	return p
}

// ProvideGrokTokenProvider creates GrokTokenProvider with OAuthRefreshAPI injection.
func ProvideGrokTokenProvider(
	accountRepo AccountRepository,
	tokenCache GeminiTokenCache,
	grokOAuthService *GrokOAuthService,
	refreshAPI *OAuthRefreshAPI,
	tempUnschedCache TempUnschedCache,
) *GrokTokenProvider {
	p := NewGrokTokenProvider(accountRepo, tokenCache)
	executor := NewGrokTokenRefresher(grokOAuthService)
	p.SetRefreshAPI(refreshAPI, executor)
	p.SetRefreshPolicy(GrokProviderRefreshPolicy())
	p.SetTempUnschedCache(tempUnschedCache)
	return p
}

// ProvideDashboardAggregationService 创建并启动仪表盘聚合服务
func ProvideDashboardAggregationService(repo DashboardAggregationRepository, timingWheel *TimingWheelService, lockCache LeaderLockCache, db *sql.DB, cfg *config.Config, settingRepo SettingRepository) *DashboardAggregationService {
	svc := NewDashboardAggregationService(repo, timingWheel, cfg)
	svc.settingRepo = settingRepo
	svc.SetLeaderLock(lockCache, db)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideUsageCleanupService 创建并启动使用记录清理任务服务
func ProvideUsageCleanupService(repo UsageCleanupRepository, timingWheel *TimingWheelService, dashboardAgg *DashboardAggregationService, cfg *config.Config) *UsageCleanupService {
	svc := NewUsageCleanupService(repo, timingWheel, dashboardAgg, cfg)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideAccountExpiryService creates and starts AccountExpiryService.
func ProvideAccountExpiryService(accountRepo AccountRepository, cfg *config.Config) *AccountExpiryService {
	svc := NewAccountExpiryService(accountRepo, time.Minute)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideOpenAICodexVersionSyncService creates and starts OpenAICodexVersionSyncService.
// 出站 Codex 身份的版本号靠它跟随官方发布，无需为了跟版本而发新版本；面板可关闭。
func ProvideOpenAICodexVersionSyncService(
	settingRepo SettingRepository,
	settingService *SettingService,
	githubClient GitHubReleaseClient,
	cfg *config.Config,
) *OpenAICodexVersionSyncService {
	svc := NewOpenAICodexVersionSyncService(settingRepo, settingService, githubClient, openAICodexVersionSyncInterval)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideClaudeCodeVersionSyncService creates and starts ClaudeCodeVersionSyncService.
// 出站 Claude Code 身份的版本号靠它跟随官方发布，无需为了跟版本而发新版本；面板可关闭。
func ProvideClaudeCodeVersionSyncService(
	settingRepo SettingRepository,
	settingService *SettingService,
	githubClient GitHubReleaseClient,
	cfg *config.Config,
) *ClaudeCodeVersionSyncService {
	svc := NewClaudeCodeVersionSyncService(settingRepo, settingService, githubClient, claudeCodeVersionSyncInterval)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideProxyExpiryService creates and starts ProxyExpiryService.
func ProvideProxyExpiryService(proxyRepo ProxyRepository, cfg *config.Config) *ProxyExpiryService {
	svc := NewProxyExpiryService(proxyRepo, time.Minute)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideNativeIPv6Service attaches IPv6 exits to account administration. It is
// not a background job: every serving process needs its source addresses.
func ProvideNativeIPv6Service(cfg *config.Config, proxies ProxyRepository, settings SettingRepository, admin AdminService) (*NativeIPv6Service, error) {
	store, ok := proxies.(NativeIPv6Store)
	if !ok {
		return nil, errors.New("proxy repository does not support native IPv6 addresses")
	}
	svc := NewNativeIPv6Service(cfg.NativeIPv6, store, settings)
	if impl, ok := admin.(*adminServiceImpl); ok {
		impl.nativeIPv6 = svc
	}
	svc.Start()
	return svc, nil
}

// ProvideSubscriptionExpiryService creates and starts SubscriptionExpiryService.
func ProvideSubscriptionExpiryService(userSubRepo UserSubscriptionRepository, settingRepo SettingRepository, notificationEmailService *NotificationEmailService, lockCache LeaderLockCache, db *sql.DB, cfg *config.Config) *SubscriptionExpiryService {
	svc := NewSubscriptionExpiryService(userSubRepo, time.Minute)
	svc.SetSettingRepository(settingRepo)
	svc.SetNotificationEmailService(notificationEmailService)
	svc.SetLeaderLock(lockCache, db)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideTimingWheelService creates and starts TimingWheelService
func ProvideTimingWheelService() (*TimingWheelService, error) {
	svc, err := NewTimingWheelService()
	if err != nil {
		return nil, err
	}
	svc.Start()
	return svc, nil
}

// ProvideDeferredService drains this process's request observations on every role.
// A full node cannot flush the last-used updates held in a gateway's memory.
func ProvideDeferredService(accountRepo AccountRepository, timingWheel *TimingWheelService) *DeferredService {
	svc := NewDeferredService(accountRepo, timingWheel, 10*time.Second)
	svc.Start()
	return svc
}

// SkipStartupSlotCleanupEnv is set automatically by the graceful supervisor when
// spawning a replacement worker while the retiring worker still serves live requests.
const SkipStartupSlotCleanupEnv = "SUB2API_SKIP_STARTUP_SLOT_CLEANUP"

// ProvideConcurrencyService creates ConcurrencyService and starts slot cleanup worker.
func ProvideConcurrencyService(cache ConcurrencyCache, accountRepo AccountRepository, cfg *config.Config, snapshot *SchedulerSnapshotService) *ConcurrencyService {
	svc := NewConcurrencyService(cache)
	poolReader, _ := accountRepo.(UpstreamPoolAccountReader)
	svc.SetUpstreamPoolAccountReader(poolReader)
	svc.performancePauses, _ = accountRepo.(PerformancePauseReader)
	if snapshot != nil && snapshot.localSnapshotReader != nil {
		svc.performancePauses = localPerformancePauseReader{reader: snapshot.localSnapshotReader}
		svc.SetUpstreamPoolAccountReader(localPoolReader{reader: snapshot.localSnapshotReader})
	} else if limits, ok := accountRepo.(ProviderLimitReader); ok {
		// A regional node has neither the provider table nor the shared counters.
		svc.SetProviderLimitReader(limits)
	}
	if runtime, ok := cache.(interface{ RunRegionalRuntime(context.Context) }); ok {
		go runtime.RunRegionalRuntime(svc.apiKeyQueueStopContext())
	}
	// This scans shared expired-slot indexes, not this process's live requests.
	// Keep request leases and regional runtime active on every role; let full
	// nodes maintain the shared backlog instead of repeating scans per gateway.
	skipCleanup := (cfg != nil && cfg.Gateway.Scheduling.SkipStartupSlotCleanup) ||
		os.Getenv(SkipStartupSlotCleanupEnv) == "1"
	if cfg != nil && cfg.RunsBackgroundJobs() && !skipCleanup {
		if err := svc.CleanupStaleProcessSlots(context.Background()); err != nil {
			logger.LegacyPrintf("service.concurrency", "Warning: startup cleanup stale process slots failed: %v", err)
		}
	}
	if cfg != nil {
		svc.SetAPIKeyQueuePolicy(APIKeyQueuePolicy{
			MaxWaiting: cfg.Gateway.APIKeyQueue.MaxWaiting,
			Timeout:    cfg.Gateway.APIKeyQueue.Timeout(),
		})
		svc.SetAccountLoadBatchCacheTTL(time.Duration(cfg.Gateway.Scheduling.LoadBatchCacheTTLMS) * time.Millisecond)
		if cfg.RunsBackgroundJobs() {
			svc.StartSlotCleanupWorker(accountRepo, cfg.Gateway.Scheduling.SlotCleanupInterval)
		}
	}
	return svc
}

// ProvideUserMessageQueueService 创建用户消息串行队列服务并启动清理 worker
func ProvideUserMessageQueueService(cache UserMsgQueueCache, rpmCache RPMCache, cfg *config.Config) *UserMessageQueueService {
	svc := NewUserMessageQueueService(cache, rpmCache, &cfg.Gateway.UserMessageQueue)
	if cfg.Gateway.UserMessageQueue.CleanupIntervalSeconds > 0 {
		svc.StartCleanupWorker(time.Duration(cfg.Gateway.UserMessageQueue.CleanupIntervalSeconds) * time.Second)
	}
	return svc
}

// ProvideSchedulerSnapshotService creates and starts SchedulerSnapshotService.
func ProvideSchedulerSnapshotService(
	cache SchedulerCache,
	outboxRepo SchedulerOutboxRepository,
	accountRepo AccountRepository,
	groupRepo GroupRepository,
	cfg *config.Config,
	authority RegionalSchedulerAuthority,
) (*SchedulerSnapshotService, error) {
	svc := NewSchedulerSnapshotService(cache, outboxRepo, accountRepo, groupRepo, cfg)
	if cfg != nil && cfg.Runtime.RegionalSchedulerFile != "" {
		runtime, err := startRegionalSchedulerRuntime(cfg, authority)
		if err != nil {
			return nil, err
		}
		svc.regionalRuntime = runtime
		if runtime.replica != nil {
			reader, err := NewRegionalSchedulerReader(runtime.replica)
			if err != nil {
				runtime.stop()
				return nil, err
			}
			svc.SetLocalSnapshotReader(reader)
		}
	}
	svc.Start()
	return svc, nil
}

// ProvideRateLimitService creates RateLimitService with optional dependencies.
func ProvideRateLimitService(
	accountRepo AccountRepository,
	usageRepo UsageLogRepository,
	cfg *config.Config,
	geminiQuotaService *GeminiQuotaService,
	tempUnschedCache TempUnschedCache,
	timeoutCounterCache TimeoutCounterCache,
	openAI403CounterCache OpenAI403CounterCache,
	settingService *SettingService,
	tokenCacheInvalidator TokenCacheInvalidator,
	ollamaCloudUsage *OllamaCloudUsageService,
	accountOps *AccountOpsService,
	tempUnschedTriggerCounter TempUnschedTriggerCounter,
	rdb *redis.Client,
) *RateLimitService {
	svc := NewRateLimitService(accountRepo, usageRepo, cfg, geminiQuotaService, tempUnschedCache)
	svc.accountOps = accountOps
	// Redis 计数让多实例共享同一条规则的错误累计；rdb 为空时构造器返回 nil，服务回退到进程内窗口。
	svc.SetTempUnschedTriggerCounter(tempUnschedTriggerCounter)
	if rdb != nil {
		svc.qualityTrigger = &quality5xxTrigger{queue: qualityqueue.NewRedis(rdb)}
	}
	if svc.qualityTrigger != nil {
		svc.qualityTrigger.immediate, _ = accountRepo.(quality5xxImmediateRepository)
	}
	if healthCache, ok := tempUnschedCache.(OpenAIAPIKeyHealthCache); ok {
		svc.SetOpenAIAPIKeyHealthCache(healthCache)
	}
	svc.SetTimeoutCounterCache(timeoutCounterCache)
	svc.SetOpenAI403CounterCache(openAI403CounterCache)
	svc.SetSettingService(settingService)
	svc.SetTokenCacheInvalidator(tokenCacheInvalidator)
	svc.SetOllamaCloudUsageProbeScheduler(ollamaCloudUsage)
	return svc
}

// ProvideOpsMetricsCollector creates and starts OpsMetricsCollector.
func ProvideOpsMetricsCollector(
	opsRepo OpsRepository,
	settingRepo SettingRepository,
	accountRepo AccountRepository,
	concurrencyService *ConcurrencyService,
	db *sql.DB,
	redisClient *redis.Client,
	cfg *config.Config,
) *OpsMetricsCollector {
	collector := NewOpsMetricsCollector(opsRepo, settingRepo, accountRepo, concurrencyService, db, redisClient, cfg)
	startBackgroundService(cfg, collector)
	return collector
}

// ProvideOpsAggregationService creates and starts OpsAggregationService (hourly/daily pre-aggregation).
func ProvideOpsAggregationService(
	opsRepo OpsRepository,
	settingRepo SettingRepository,
	db *sql.DB,
	redisClient *redis.Client,
	cfg *config.Config,
) *OpsAggregationService {
	svc := NewOpsAggregationService(opsRepo, settingRepo, db, redisClient, cfg)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideOpsAlertEvaluatorService creates and starts OpsAlertEvaluatorService.
func ProvideOpsAlertEvaluatorService(
	opsService *OpsService,
	opsRepo OpsRepository,
	emailService *EmailService,
	redisClient *redis.Client,
	cfg *config.Config,
	proxyRepo ProxyRepository,
) *OpsAlertEvaluatorService {
	svc := NewOpsAlertEvaluatorService(opsService, opsRepo, emailService, redisClient, cfg, proxyRepo)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideOpsCleanupService creates and starts OpsCleanupService (cron scheduled).
// channelMonitorSvc 让维护任务（聚合 + 历史/聚合软删）跟随 ops 清理 cron 一起跑，
// 共享 leader lock + heartbeat。
// settingRepo 让 cleanup service 自己读 ops_advanced_settings.data_retention 覆盖 cfg；
// opsService 用来反向注入 cleanup hook，以便 UI 改清理设置时能 Reload cron。
func ProvideOpsCleanupService(
	opsRepo OpsRepository,
	db *sql.DB,
	redisClient *redis.Client,
	cfg *config.Config,
	channelMonitorSvc *ChannelMonitorService,
	settingRepo SettingRepository,
	opsService *OpsService,
) *OpsCleanupService {
	svc := NewOpsCleanupService(opsRepo, db, redisClient, cfg, channelMonitorSvc, settingRepo)
	startBackgroundService(cfg, svc)
	if opsService != nil && cfg.RunsBackgroundJobs() {
		opsService.SetCleanupReloader(svc)
	}
	return svc
}

func ProvideOpsSystemLogSink(opsRepo OpsRepository) *OpsSystemLogSink {
	sink := NewOpsSystemLogSink(opsRepo)
	// The sink drains process-local warning/error and request log events. A
	// gateway must keep this writer even though global aggregation is full-only.
	sink.Start()
	logger.SetSink(sink)
	return sink
}

// ProvideAuditLogService keeps local audit writes on every role and runs shared
// retention cleanup only on full nodes.
// 停止逻辑挂在 cmd/server 的 provideCleanup。
func ProvideAuditLogService(repo AuditLogRepository, settingService *SettingService, cfg *config.Config) *AuditLogService {
	svc := NewAuditLogService(repo, settingService)
	svc.StartWriter()
	if cfg.RunsBackgroundJobs() {
		svc.StartRetentionCleanup()
	}
	return svc
}

func buildIdempotencyConfig(cfg *config.Config) IdempotencyConfig {
	idempotencyCfg := DefaultIdempotencyConfig()
	if cfg != nil {
		if cfg.Idempotency.DefaultTTLSeconds > 0 {
			idempotencyCfg.DefaultTTL = time.Duration(cfg.Idempotency.DefaultTTLSeconds) * time.Second
		}
		if cfg.Idempotency.SystemOperationTTLSeconds > 0 {
			idempotencyCfg.SystemOperationTTL = time.Duration(cfg.Idempotency.SystemOperationTTLSeconds) * time.Second
		}
		if cfg.Idempotency.ProcessingTimeoutSeconds > 0 {
			idempotencyCfg.ProcessingTimeout = time.Duration(cfg.Idempotency.ProcessingTimeoutSeconds) * time.Second
		}
		if cfg.Idempotency.FailedRetryBackoffSeconds > 0 {
			idempotencyCfg.FailedRetryBackoff = time.Duration(cfg.Idempotency.FailedRetryBackoffSeconds) * time.Second
		}
		if cfg.Idempotency.MaxStoredResponseLen > 0 {
			idempotencyCfg.MaxStoredResponseLen = cfg.Idempotency.MaxStoredResponseLen
		}
		idempotencyCfg.ObserveOnly = cfg.Idempotency.ObserveOnly
	}
	return idempotencyCfg
}

func ProvideIdempotencyCoordinator(repo IdempotencyRepository, cfg *config.Config) *IdempotencyCoordinator {
	coordinator := NewIdempotencyCoordinator(repo, buildIdempotencyConfig(cfg))
	SetDefaultIdempotencyCoordinator(coordinator)
	return coordinator
}

func ProvideSystemOperationLockService(repo IdempotencyRepository, cfg *config.Config) *SystemOperationLockService {
	return NewSystemOperationLockService(repo, buildIdempotencyConfig(cfg))
}

func ProvideIdempotencyCleanupService(repo IdempotencyRepository, cfg *config.Config) *IdempotencyCleanupService {
	svc := NewIdempotencyCleanupService(repo, cfg)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideGeminiCachedContentService creates GeminiCachedContentService and starts its mutation recovery loop.
func ProvideGeminiCachedContentService(repo GeminiCachedContentRepository, compat *GeminiMessagesCompatService, cfg *config.Config) *GeminiCachedContentService {
	svc := NewGeminiCachedContentService(repo, compat, cfg)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideScheduledTestService creates ScheduledTestService.
// ProvideSupportTicketService builds the ticket service with the AI
// pre-review hook attached; the engine reads tickets through the repository,
// so there is no service-to-service cycle.
func ProvideScheduledTestService(
	planRepo ScheduledTestPlanRepository,
	resultRepo ScheduledTestResultRepository,
	templateRepo QualityRuleTemplateRepository,
	accountTests *AccountTestService,
	settings ...SettingRepository,
) *ScheduledTestService {
	svc := NewScheduledTestService(planRepo, resultRepo)
	svc.templateRepo = templateRepo
	svc.accountTests = accountTests
	if len(settings) > 0 {
		svc.settings = settings[0]
	}
	if accountTests != nil {
		svc.qualityModels = svc.accountQualityModels
	}
	return svc
}

// ProvideScheduledTestServiceWithSettings gives Wire a fixed settings dependency.
func ProvideScheduledTestServiceWithSettings(planRepo ScheduledTestPlanRepository, resultRepo ScheduledTestResultRepository, templateRepo QualityRuleTemplateRepository, accountTests *AccountTestService, settings SettingRepository) *ScheduledTestService {
	return ProvideScheduledTestService(planRepo, resultRepo, templateRepo, accountTests, settings)
}

// ProvideScheduledTestRunnerService creates and starts ScheduledTestRunnerService.
func ProvideScheduledTestRunnerService(
	planRepo ScheduledTestPlanRepository,
	scheduledSvc *ScheduledTestService,
	accountTestSvc *AccountTestService,
	rateLimitSvc *RateLimitService,
	lockCache LeaderLockCache,
	db *sql.DB,
	cfg *config.Config,
	judge *QualityJudgeService,
	rdb *redis.Client,
	groupTests *PelicanGroupTestService,
	monitor *ChannelMonitorV2Service,
	concurrency *ConcurrencyService,
) *ScheduledTestRunnerService {
	svc := NewScheduledTestRunnerService(planRepo, scheduledSvc, accountTestSvc, rateLimitSvc, cfg)
	if rdb != nil {
		svc.qualityTrigger = &quality5xxTrigger{queue: qualityqueue.NewRedis(rdb)}
	}
	if accountTestSvc != nil {
		svc.oauth429Repo, _ = accountTestSvc.accountRepo.(OAuth429Repository)
	}
	svc.oauth429Slots = concurrency
	if judge != nil {
		svc.judgeQuality = judge.Judge
	}
	svc.groupTests = groupTests
	if monitor != nil {
		svc.candyMonitor = monitor.candy
	}
	svc.SetLeaderLock(lockCache, db)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideOpsScheduledReportService creates and starts OpsScheduledReportService.
func ProvideOpsScheduledReportService(
	opsService *OpsService,
	userService *UserService,
	emailService *EmailService,
	redisClient *redis.Client,
	cfg *config.Config,
) *OpsScheduledReportService {
	svc := NewOpsScheduledReportService(opsService, userService, emailService, redisClient, cfg)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideAPIKeyAuthCacheInvalidator 提供 API Key 认证缓存失效能力
func ProvideAPIKeyAuthCacheInvalidator(apiKeyService *APIKeyService) APIKeyAuthCacheInvalidator {
	// Start Pub/Sub subscriber for L1 cache invalidation across instances
	apiKeyService.StartAuthCacheInvalidationSubscriber(context.Background())
	return apiKeyService
}

// ProvideImageStorageSettingService 构造异步生图对象存储的后台设置服务。
//
// config.yaml 里的 image_storage 作为回落：后台从未保存过设置时沿用它，
// 使升级前已通过配置文件开启该功能的部署不被打断。
func ProvideImageStorageSettingService(
	settingRepo SettingRepository,
	encryptor SecretEncryptor,
	backup *BackupService,
	factory ImageStorageFactory,
	cfg *config.Config,
) *ImageStorageSettingService {
	if cfg.ImageStorage.Enabled && !cfg.ImageStorage.Active() {
		// 列出具体缺失的键。若这些键其实已在环境变量里设过，说明它们没被读进来，
		// 请确认 setDefaults 中已为其注册默认值（见 config.setEnvReachableDefaults）。
		logger.L().Warn("image_storage.enabled is true in config but object storage is not fully configured; configure it in the admin UI or complete the config file",
			zap.Strings("missing_keys", cfg.ImageStorage.MissingCredentialKeys()))
	}
	return NewImageStorageSettingService(settingRepo, encryptor, backup, factory, cfg.ImageStorage)
}

// ProvideImageTaskService 构造异步图片任务服务。
//
// 对象存储是异步图片任务的启用前提：仅当开关打开且凭证齐全时功能才可用，否则整体禁用
// （handler 返回 404，不创建任务、不写 Redis），从而避免大 base64 结果撑爆 Redis。
// 启用状态由 settings 服务在运行时解析，因此后台改开关后无需重启即可生效。
func ProvideImageTaskService(store ImageTaskStore, settings *ImageStorageSettingService, cfg *config.Config) *ImageTaskService {
	resultTTL := defaultImageTaskTTL
	if cfg.ImageTaskResultTTLSeconds > 0 {
		resultTTL = time.Duration(cfg.ImageTaskResultTTLSeconds) * time.Second
	}
	return NewImageTaskServiceWithResolverAndResultTTL(store, settings.Resolver(), defaultImageTaskTTL, defaultImageTaskExecutionTimeout, resultTTL)
}

// ProvideBackupService creates and starts BackupService
func ProvideBackupService(
	settingRepo SettingRepository,
	cfg *config.Config,
	encryptor SecretEncryptor,
	storeFactory BackupObjectStoreFactory,
	dumper DBDumper,
	lockCache LeaderLockCache,
	db *sql.DB,
) *BackupService {
	svc := NewBackupService(settingRepo, cfg, encryptor, storeFactory, dumper)
	svc.SetLeaderLock(lockCache, db)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideOpsService constructs OpsService and wires the SettingService-backed quota
// auto-pause cache sink. Mirrors the SetCleanupReloader pattern: OpsService doesn't
// hold a *SettingService reference, but wire injects a tiny callback so writes to
// ops_advanced_settings immediately propagate into the scheduler hot-path cache.
func ProvideOpsService(
	accountOps *AccountOpsService,
	opsRepo OpsRepository,
	settingRepo SettingRepository,
	cfg *config.Config,
	accountRepo AccountRepository,
	userRepo UserRepository,
	concurrencyService *ConcurrencyService,
	gatewayService *GatewayService,
	openAIGatewayService *OpenAIGatewayService,
	geminiCompatService *GeminiMessagesCompatService,
	antigravityGatewayService *AntigravityGatewayService,
	systemLogSink *OpsSystemLogSink,
	settingService *SettingService,
	authCacheInvalidationWorker *AuthCacheInvalidationWorker,
	apiKeyService *APIKeyService,
) *OpsService {
	svc := NewOpsService(
		opsRepo,
		settingRepo,
		cfg,
		accountRepo,
		userRepo,
		concurrencyService,
		gatewayService,
		openAIGatewayService,
		geminiCompatService,
		antigravityGatewayService,
		systemLogSink,
	)
	if settingService != nil {
		svc.SetOpenAIQuotaAutoPauseSettingsSink(settingService.SetOpenAIQuotaAutoPauseSettings)
		// Optional warm-up so the first scheduled request after process start observes
		// a populated cache rather than zero defaults. Best-effort, sync-bounded.
		settingService.WarmOpenAIQuotaAutoPauseSettings(context.Background())
	}
	svc.SetAutoConfigObserver(accountOps.ObserveConcurrencyResult)
	svc.authCacheInvalidationWorker = authCacheInvalidationWorker
	svc.apiKeyService = apiKeyService
	svc.StartRuntimeSettingsRefresh(context.Background())
	accountOps.setOpenAIAPIKeyFallbackSLAReader(svc, settingService)
	svc.StartAIOpsController(context.Background())
	return svc
}

// ProvideOpsIngressRejectAggregator starts the bounded security aggregation
// runtime and attaches it to OpsService, which is the middleware recorder.
func ProvideOpsIngressRejectAggregator(opsRepo OpsRepository, opsService *OpsService) *OpsIngressRejectAggregator {
	repo, ok := opsRepo.(OpsIngressRejectRepository)
	if !ok {
		return nil
	}
	aggregator := NewOpsIngressRejectAggregator(repo)
	aggregator.Start()
	opsService.SetIngressRejectAggregator(aggregator)
	return aggregator
}

// ProvideSettingService wires SettingService with group reader and proxy repo.
func ProvideSettingService(scopedKeys ScopedAdminKeyRepository, settingRepo SettingRepository, groupRepo GroupRepository, proxyRepo ProxyRepository, cfg *config.Config) *SettingService {
	svc := NewSettingService(settingRepo, cfg)
	svc.scopedAdminKeyRepo = scopedKeys
	svc.SetDefaultSubscriptionGroupReader(groupRepo)
	svc.SetProxyRepository(proxyRepo)
	if err := svc.LoadForwardedClientIPSettings(context.Background()); err != nil {
		logger.LegacyPrintf("service.setting", "Warning: load forwarded client IP settings failed: %v", err)
	}
	if err := svc.MigrateOpenAIAllowClaudeCodeCodexPluginSetting(context.Background()); err != nil {
		logger.LegacyPrintf("service.setting", "Warning: migrate openai allow Claude Code Codex plugin setting failed: %v", err)
	}
	if err := svc.MigrateCodexBodyFingerprintToSignals(context.Background()); err != nil {
		logger.LegacyPrintf("service.setting", "Warning: migrate codex body fingerprint to signals failed: %v", err)
	}
	if err := svc.MigrateGrokDefaultTextModel(context.Background()); err != nil {
		logger.LegacyPrintf("service.setting", "Warning: migrate Grok default text model failed: %v", err)
	}
	antigravity.SetUserAgentVersionResolver(svc.GetAntigravityUserAgentVersion)
	// enforceCodexIdentityHeaders 是所有 Codex 出站路径共用的纯函数收口点，拿不到 ctx，
	// 故注入无参解析器；解析器内部自带 60s TTL 缓存，热路径不触库。
	SetCodexCanonicalUserAgentResolver(func() string {
		return svc.GetOpenAICodexCanonicalUserAgent(context.Background())
	})
	// Claude CLI 伪装版本号同理：运行期解析（面板手动值 → 后台同步值 → 内置基线），
	// 解析器内部自带 60s TTL 缓存，热路径不触库。
	claude.SetCLIVersionResolver(func() string {
		return svc.GetClaudeCodeClientVersion(context.Background())
	})
	return svc
}

// ProvideBillingCacheService wires BillingCacheService with its RPM dependencies.
func ProvideBillingCacheService(
	cache BillingCache,
	userRepo UserRepository,
	subRepo UserSubscriptionRepository,
	apiKeyRepo APIKeyRepository,
	rpmCache UserRPMCache,
	rateRepo UserGroupRateRepository,
	cfg *config.Config,
	userPlatformQuotaRepo UserPlatformQuotaRepository,
	balanceNotifyService *BalanceNotifyService,
) *BillingCacheService {
	svc := NewBillingCacheService(cache, userRepo, subRepo, apiKeyRepo, rpmCache, rateRepo, cfg, userPlatformQuotaRepo)
	svc.SetBalanceRejectionNotifier(balanceNotifyService)
	return svc
}

// ProvideAPIKeyService wires APIKeyService and connects rate-limit cache invalidation.
func ProvideAPIKeyService(
	apiKeyRepo APIKeyRepository,
	userRepo UserRepository,
	groupRepo GroupRepository,
	userSubRepo UserSubscriptionRepository,
	userGroupRateRepo UserGroupRateRepository,
	cache APIKeyCache,
	cfg *config.Config,
	billingCacheService *BillingCacheService,
	concurrencyService *ConcurrencyService,
	authority RegionalAuthAuthority,
	autoCredit AutoCreditRepository,
) (*APIKeyService, error) {
	svc := NewAPIKeyService(apiKeyRepo, userRepo, groupRepo, userSubRepo, userGroupRateRepo, cache, cfg)
	svc.SetRateLimitCacheInvalidator(billingCacheService)
	if billingCacheService != nil {
		svc.SetBalanceRejectionNotifier(billingCacheService.balanceRejectionNotifier)
	}
	svc.SetConcurrencyService(concurrencyService)
	if cfg != nil && cfg.Runtime.RegionalAuthFile != "" {
		runtime, err := startRegionalAuthRuntime(cfg, authority)
		if err != nil {
			return nil, err
		}
		svc.regionalAuthRuntime = runtime
		if runtime.replica != nil {
			reader, err := NewRegionalAuthReader(runtime.replica, runtime.cfg.AuthLookupKey)
			if err != nil {
				runtime.stop()
				return nil, err
			}
			svc.localAuth = reader
		}
	}
	if cfg == nil || cfg.Runtime.Role != config.RuntimeRoleGateway {
		svc.SetAutoCredit(autoCredit, billingCacheService)
	}
	return svc, nil
}

// ProvideAPIKeyServiceWithGroupProtection keeps the existing constructor compatible.
func ProvideAPIKeyServiceWithGroupProtection(
	apiKeyRepo APIKeyRepository, userRepo UserRepository, groupRepo GroupRepository,
	userSubRepo UserSubscriptionRepository, userGroupRateRepo UserGroupRateRepository,
	cache APIKeyCache, cfg *config.Config, billingCacheService *BillingCacheService,
	concurrencyService *ConcurrencyService, authority RegionalAuthAuthority,
	autoCredit AutoCreditRepository, protection *GroupAntiDistillationService, settings SettingRepository,
	accountProtection *AccountAntiDistillationService,
	teams *TeamService, sites *SubsiteService, db *sql.DB,
) (*APIKeyService, error) {
	svc, err := ProvideAPIKeyService(apiKeyRepo, userRepo, groupRepo, userSubRepo, userGroupRateRepo, cache, cfg, billingCacheService, concurrencyService, authority, autoCredit)
	if err == nil {
		svc.SetCollaboration(teams, sites)
		if sites != nil {
			sites.afterTransfer = func(ctx context.Context, owner int64) {
				svc.InvalidateAuthCacheByUserID(ctx, owner)
				if billingCacheService != nil {
					if err := billingCacheService.InvalidateUserBalance(ctx, owner); err != nil {
						logger.LegacyPrintf("service.subsite", "invalidate balance for owner %d: %v", owner, err)
					}
				}
			}
		}
		svc.AppOAuth = NewAppOAuthService(db, svc)
		svc.groupAntiDistillation = protection
		svc.accountAntiDistillation = accountProtection
		svc.SetGroupPolicy(NewSettingService(settings, nil))
	}
	return svc, err
}

// ProviderSet is the Wire provider set for all services
var ProviderSet = wire.NewSet(
	ProvideTeamService,
	NewSubsiteService,
	ProvideQQBotService,
	ProvideAutoCreditEmailWorker,
	ProvideAccountPerformanceService,
	ProvideRequestCaptureManager,
	// Core services
	ProvideAuthService,
	NewPasskeyService,
	NewUserService,
	ProvideAPIKeyServiceWithGroupProtection,
	NewGroupAntiDistillationService,
	NewAccountAntiDistillationService,
	NewSecurityPenaltyService,
	NewMCPOAuthService,
	ProvideAPIKeyAuthCacheInvalidator,
	ProvideAuthCacheInvalidationWorker,
	NewGroupService,
	NewCompositeRouteResolver,
	NewAccountService,
	NewProxyService,
	NewLotteryService,
	ProvideRedeemService,
	ProvideCatfkService,
	NewPromoService,
	ProvideUsageService,
	NewDashboardService,
	ProvidePricingService,
	ProvideBillingService,
	ProvideBillingCacheService,
	NewAnnouncementService,
	ProvideAdminService,
	NewGatewayService,
	ProvideOpenAIGatewayService,
	NewSafetyPromptStore,
	wire.Struct(new(OpenAIGatewayDependencies), "*"),
	ProvideCodexHarvestService,
	ProvideImageStorageSettingService,
	ProvideImageTaskService,
	ProvideBatchImageModelPricingResolver,
	NewBatchImagePublicService,
	NewBatchImageDownloadService,
	ProvideBatchImageCleanupService,
	ProvideBatchImageWorkerRuntime,
	wire.Bind(new(AccountRuntimeBlocker), new(*OpenAIGatewayService)),
	NewOAuthService,
	ProvideOpenAIOAuthService,
	ProvideOpenAIOAuthReauthService,
	ProvideGrokOAuthService,
	wire.Bind(new(GrokOAuthTokenService), new(*GrokOAuthService)),
	NewGeminiOAuthService,
	ProvideGeminiCachedContentService,
	NewGeminiQuotaService,
	NewCompositeTokenCacheInvalidator,
	wire.Bind(new(TokenCacheInvalidator), new(*CompositeTokenCacheInvalidator)),
	NewAntigravityOAuthService,
	ProvideOAuthRefreshAPI,
	ProvideGeminiTokenProvider,
	ProvideGeminiMessagesCompatService,
	ProvideAntigravityTokenProvider,
	ProvideGrokTokenProvider,
	ProvideOpenAITokenProvider,
	ProvideOpenAIQuotaService,
	ProvideOpenAIQuotaAutoResetService,
	ProvideGrokQuotaService,
	ProvideCNProviderQuotaService,
	ProvideCNProviderBalanceService,
	ProvideCNProviderBalanceCheckService,
	ProvideClaudeTokenProvider,
	NewAntigravityGatewayService,
	ProvideRateLimitService,
	ProvideAccountUsageService,
	ProvideAccountTestService,
	ProvideUpstreamBillingProbeService,
	ProvideOllamaCloudUsageService,
	ProvideOpenCodeGoUsageService,
	ProvideSettingService,
	NewDataManagementService,
	ProvideBackupService,
	ProvideOpsSystemLogSink,
	ProvideOpsService,
	ProvideOpsIngressRejectAggregator,
	ProvideAuditLogService,
	ProvideOpsMetricsCollector,
	ProvideOpsAggregationService,
	ProvideOpsAlertEvaluatorService,
	ProvideOpsCleanupService,
	ProvideOpsScheduledReportService,
	ProvideAccountOpsService,
	NewOpenAIReloginService,
	ProvideAccountTokenGuardV2Service,
	ProvideEmailService,
	NewNotificationEmailService,
	ProvideEmailQueueService,
	NewTurnstileService,
	NewTencentCaptchaService,
	NewAliyunCaptchaService,
	NewSubscriptionService,
	wire.Bind(new(DefaultSubscriptionAssigner), new(*SubscriptionService)),
	ProvideConcurrencyService,
	ProvideUserMessageQueueService,
	ProvideUsageRecordWorkerPool,
	ProvideSchedulerSnapshotService,
	NewIdentityService,
	ProvideCRSSyncService,
	ProvideUpdateService,
	ProvideTokenRefreshService,
	wire.Bind(new(GrokOAuthReconciler), new(*TokenRefreshService)),
	ProvideAccountExpiryService,
	ProvideOpenAICodexVersionSyncService,
	ProvideClaudeCodeVersionSyncService,
	ProvideProxyExpiryService,
	ProvideNativeIPv6Service,
	ProvideSubscriptionExpiryService,
	ProvideTimingWheelService,
	ProvideDashboardAggregationService,
	ProvideUsageCleanupService,
	ProvideDeferredService,
	NewAntigravityQuotaFetcher,
	NewGrokQuotaFetcher,
	NewUserAttributeService,
	NewUsageCache,
	NewTotpService,
	NewErrorPassthroughService,
	NewTLSFingerprintProfileService,
	ProvidePluginManager,
	NewDigestSessionStore,
	ProvideIdempotencyCoordinator,
	ProvideSystemOperationLockService,
	ProvideIdempotencyCleanupService,
	ProvidePelicanShowcaseService,
	NewPelicanGroupTestService,
	NewControlledExperimentGateway,
	NewControlledExperimentService,
	ProvideScheduledTestServiceWithSettings,
	ProvideScheduledTestRunnerService,
	NewQualityJudgeService,
	NewGroupCapacityService,
	NewChannelService,
	wire.Bind(new(ChannelCacheInvalidator), new(*ChannelService)),
	ProvidePublicTransitService,
	NewModelPricingResolver,
	NewModelPlazaPerformanceService,
	NewCustomUpstreamService,
	NewModelPlazaService,
	ProvideContentModerationService,
	NewAffiliateService,
	ProvidePaymentConfigService,
	ProvidePaymentService,
	ProvidePaymentOrderExpiryService,
	ProvideBalanceNotifyService,
	ProvideChannelMonitorService,
	ProvideChannelMonitorRunner,
	NewChannelMonitorQuotaFetcher,
	ProvideChannelMonitorV2Service,
	ProvideChannelMonitorV2Aggregator,
	ProvideChannelMonitorV3Service,
	ProvideChannelMonitorV3Prober,
	ProvideSupportTicketService,
	NewSupportTicketAIReviewService,
	NewChannelMonitorRequestTemplateService,
	ProvideUserPlatformQuotaUsageFlusher,
	NewUsageBillingLaneCombiner,
	ProvideUsageBillingRepository,
)

// ProvideUsageBillingRepository 以按用户合并结算的通道作为各服务使用的计费仓储。
func ProvideUsageBillingRepository(lanes *UsageBillingLaneCombiner) UsageBillingRepository {
	if durable, ok := lanes.repo.(DurableUsageBillingRepository); ok {
		wrapped := &durableUsageBillingLanes{UsageBillingLaneCombiner: lanes, DurableUsageBillingRepository: durable}
		if settlement, ok := lanes.repo.(UsageSettlementRepository); ok {
			return &upstreamUsageBillingLanes{wrapped, settlement}
		}
		return wrapped
	}
	return lanes
}

type upstreamUsageBillingLanes struct {
	*durableUsageBillingLanes
	UsageSettlementRepository
}

// Staged delivery keeps its transactional journal and cache acknowledgement.
// Direct Apply users use service lanes; staged delivery uses repository lanes.
type durableUsageBillingLanes struct {
	*UsageBillingLaneCombiner
	DurableUsageBillingRepository
}

func (r *durableUsageBillingLanes) RecoverStagedUsageBilling(ctx context.Context, key UsageBillingEventKey) (*UsageBillingRecovery, error) {
	if worker, ok := r.DurableUsageBillingRepository.(interface {
		RecoverStagedUsageBilling(context.Context, UsageBillingEventKey) (*UsageBillingRecovery, error)
	}); ok {
		return worker.RecoverStagedUsageBilling(ctx, key)
	}
	return r.ApplyStagedUsageBilling(ctx, key)
}

// Preserve retry rotation so a failed cache invalidation cannot starve later receipts.
func (r *durableUsageBillingLanes) DeferUsageBillingCache(ctx context.Context, key UsageBillingEventKey) error {
	if retry, ok := r.DurableUsageBillingRepository.(interface {
		DeferUsageBillingCache(context.Context, UsageBillingEventKey) error
	}); ok {
		return retry.DeferUsageBillingCache(ctx, key)
	}
	return nil
}

// ProvidePublicTransitService wires the optional passive-monitor repository
// without changing NewPublicTransitService's constructor contract.
func ProvidePublicTransitService(
	channelService *ChannelService,
	monitorService *ChannelMonitorService,
	settingService *SettingService,
	paymentConfig *PaymentConfigService,
	groupRepo GroupRepository,
	usageRepo UsageLogRepository,
	opsRepo OpsRepository,
	monitorV2 *ChannelMonitorV2Service,
) *PublicTransitService {
	svc := NewPublicTransitService(channelService, monitorService, settingService, paymentConfig, groupRepo, usageRepo)
	svc.SetChannelMonitorV2Service(monitorV2)
	if passiveRepo, ok := any(opsRepo).(PublicTransitPassiveMonitorRepository); ok {
		svc.SetPassiveMonitorRepository(passiveRepo)
	}
	return svc
}

// ProvideUserPlatformQuotaUsageFlusher 创建并启动 UserPlatformQuotaUsageFlusher。
func ProvideUserPlatformQuotaUsageFlusher(cfg *config.Config, cache BillingCache, quotaRepo UserPlatformQuotaRepository, tw *TimingWheelService) *UserPlatformQuotaUsageFlusher {
	svc := NewUserPlatformQuotaUsageFlusher(cfg, cache, quotaRepo, tw)
	svc.Start()
	return svc
}

// ProvidePaymentConfigService wraps NewPaymentConfigService to accept the named
// payment.EncryptionKey type instead of raw []byte, avoiding Wire ambiguity.
func ProvidePaymentConfigService(entClient *dbent.Client, settingRepo SettingRepository, key payment.EncryptionKey) *PaymentConfigService {
	return NewPaymentConfigService(entClient, settingRepo, []byte(key))
}

// ProvideBalanceNotifyService creates BalanceNotifyService
func ProvideBalanceNotifyService(emailService *EmailService, settingRepo SettingRepository, accountRepo AccountRepository, notificationEmailService *NotificationEmailService) *BalanceNotifyService {
	svc := NewBalanceNotifyService(emailService, settingRepo, accountRepo)
	svc.SetNotificationEmailService(notificationEmailService)
	return svc
}

// ProvidePaymentService creates PaymentService and attaches notification email delivery.
func ProvidePaymentService(entClient *dbent.Client, registry *payment.Registry, loadBalancer payment.LoadBalancer, redeemService *RedeemService, subscriptionSvc *SubscriptionService, configService *PaymentConfigService, userRepo UserRepository, groupRepo GroupRepository, affiliateService *AffiliateService, notificationEmailService *NotificationEmailService, lottery *LotteryService) *PaymentService {
	svc := NewPaymentService(entClient, registry, loadBalancer, redeemService, subscriptionSvc, configService, userRepo, groupRepo, affiliateService)
	svc.lottery = lottery
	svc.SetNotificationEmailService(notificationEmailService)
	return svc
}

// ProvidePaymentOrderExpiryService creates and starts PaymentOrderExpiryService.
func ProvidePaymentOrderExpiryService(paymentSvc *PaymentService, catfk *CatfkService, lockCache LeaderLockCache, db *sql.DB, cfg *config.Config) *PaymentOrderExpiryService {
	svc := NewPaymentOrderExpiryService(paymentSvc, 60*time.Second)
	svc.catfk = catfk
	svc.SetLeaderLock(lockCache, db)
	startBackgroundService(cfg, svc)
	return svc
}

// ProvideChannelMonitorService 创建渠道监控服务（CRUD + RunCheck + 用户视图聚合）。
// 加密器复用 wire 中已注入的 SecretEncryptor（AES-256-GCM）。
// settingService gates RunCheck via channel_monitor_enabled + channel_monitor_mode.
func ProvideChannelMonitorService(
	repo ChannelMonitorRepository,
	encryptor SecretEncryptor,
	settingService *SettingService,
) *ChannelMonitorService {
	svc := NewChannelMonitorService(repo, encryptor)
	svc.SetRuntimeReader(settingService)
	return svc
}

// ProvideChannelMonitorRunner 创建并启动渠道监控调度器。
// 通过 SetScheduler 注入回 service 后再 Start，确保启动时加载所有 enabled monitor，
// 后续 CRUD 也能即时同步任务表。Runner.Stop 由 cleanup function 调用。
// settingService 用于 runner 每次 fire 读取功能开关。
// quotaFetcher（账号侧用量聚合）也在此注入：accountUsage/CN 服务在 wire 图中
// 晚于 channelMonitorService 构造，走 setter 注入避免调整既有构造顺序。
func ProvideChannelMonitorRunner(
	svc *ChannelMonitorService,
	settingService *SettingService,
	quotaFetcher *ChannelMonitorQuotaFetcher,
	cfg *config.Config,
	lockCache LeaderLockCache,
) *ChannelMonitorRunner {
	r := NewChannelMonitorRunner(svc, settingService)
	r.SetLeaderLock(lockCache)
	if svc != nil {
		// Ensure runtime reader is set even if ProvideChannelMonitorService
		// was constructed without settings (tests / alternate providers).
		svc.SetRuntimeReader(settingService)
		svc.SetScheduler(r)
		svc.SetQuotaFetcher(quotaFetcher)
	}
	startBackgroundService(cfg, r)
	return r
}

// ProvideChannelMonitorV2Service wires settings for user-facing privacy flags
// (e.g. hide RPM/TPM throughput).
func ProvideChannelMonitorV2Service(repo ChannelMonitorV2Repository, settingService *SettingService, groups *PelicanGroupTestService) *ChannelMonitorV2Service {
	svc := NewChannelMonitorV2Service(repo)
	svc.SetRuntimeReader(settingService)
	svc.candy = newChannelMonitorV2CandyService(repo, groups, settingService)
	return svc
}

// ProvideChannelMonitorV3Service wires the component status page. It reads
// the V2 passive aggregates, which the V2 aggregator keeps in v2 and v3 mode.
func ProvideChannelMonitorV3Service(repo ChannelMonitorV3Repository, groupRepo GroupRepository) *ChannelMonitorV3Service {
	return NewChannelMonitorV3Service(repo, groupRepo)
}

// ProvideChannelMonitorV3Prober starts the opt-in idle probes of V3, which send
// requests only for checked groups while the site shows V3.
func ProvideChannelMonitorV3Prober(repo ChannelMonitorV3Repository, groups *PelicanGroupTestService, settingService *SettingService, cfg *config.Config) *ChannelMonitorV3Prober {
	prober := NewChannelMonitorV3Prober(repo, groups, settingService)
	startBackgroundService(cfg, prober)
	return prober
}

// ProvideChannelMonitorV2Aggregator starts the passive minute-rollup worker.
// Aggregation only runs when channel_monitor_enabled=true and mode=v2 (and V2 config enabled).
// Set CHANNEL_MONITOR_V2_DISABLE_AGGREGATOR=1 to skip Start (local demo with seeded facts).
func ProvideChannelMonitorV2Aggregator(repo ChannelMonitorV2Repository, db *sql.DB, settingService *SettingService, cfg *config.Config) *ChannelMonitorV2Aggregator {
	aggregator := NewChannelMonitorV2Aggregator(repo, db, settingService)
	if os.Getenv("CHANNEL_MONITOR_V2_DISABLE_AGGREGATOR") == "1" {
		return aggregator
	}
	startBackgroundService(cfg, aggregator)
	return aggregator
}

func ProvideAccountOpsService(settings SettingRepository, repo AccountOpsRepository, email *EmailService, accounts AccountRepository, groups GroupRepository, cfg *config.Config, encryptor SecretEncryptor, usageCache *UsageCache, usageLogs UsageLogRepository, geminiQuota *GeminiQuotaService, newAPI NewAPIAuthorizationRepository) *AccountOpsService {
	svc := NewAccountOpsService(settings, repo, email)
	svc.SetNotificationDependencies(accounts, encryptor, cfg.Totp.EncryptionKeyConfigured, cfg.Timezone)
	svc.SetNewAPIGroupReader(newAPI)
	svc.SetNotificationUsageCache(usageCache)
	svc.SetNotificationQuotaReaders(usageLogs, geminiQuota)
	svc.autoAccounts, _ = accounts.(AccountConcurrencyRepository)
	svc.autoGroups = groups
	if routing, ok := accounts.(OAuth429RoutingConfigurator); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		svc.oauth429Routing, svc.oauth429RoutingErr = routing.ConfigureOAuth429Routing(ctx, oauth429ConfiguredCompactModel(cfg))
		cancel()
	}
	svc.start(cfg.RunsBackgroundJobs())
	return svc
}

func ProvideAccountTokenGuardV2Service(repo AccountTokenGuardV2Repository, settings SettingRepository, admin AdminService,
	openAIGateway *OpenAIGatewayService, reauth *OpenAIOAuthReauthService,
	cfg *config.Config,
) *AccountTokenGuardV2Service {
	svc := NewAccountTokenGuardV2Service(repo, settings, admin, openAIGateway, reauth)
	if recorder, ok := repo.(CredentialOperationRefreshRecorder); ok && reauth != nil && reauth.oauth != nil {
		reauth.oauth.SetRefreshFailureRecorder(recorder)
	}
	startBackgroundService(cfg, svc)
	return svc
}

func ProvideCRSSyncService(accounts AccountRepository, proxies ProxyRepository, oauth *OAuthService, openai *OpenAIOAuthService, gemini *GeminiOAuthService, cfg *config.Config, settings *SettingService, groups GroupRepository) *CRSSyncService {
	svc := NewCRSSyncService(accounts, proxies, oauth, openai, gemini, cfg)
	defaults := &adminServiceImpl{settingService: settings, groupRepo: groups}
	svc.autoConfigure = defaults.ApplyOAuthAutoConfig
	return svc
}

// ProvideContentModerationService reuses the existing fixed TOTP AES-GCM key.
func ProvideContentModerationService(accounts AccountRepository, settings SettingRepository, repo ContentModerationRepository, hashes ContentModerationHashCache, groups GroupRepository, users UserRepository, proxies ProxyRepository, invalidator APIKeyAuthCacheInvalidator, email *EmailService, db *sql.DB, cipher SecretEncryptor, cfg *config.Config) *ContentModerationService {
	s := NewContentModerationService(settings, repo, hashes, groups, users, proxies, invalidator, email)
	s.accountRepo = accounts
	s.cyberEvidence = cyberevidence.New(cyberevidence.NewSQLStore(db), cipher, cfg != nil && cfg.Totp.EncryptionKeyConfigured)
	return s
}

func ProvideAccountPerformanceService(repo AccountPerformanceRepository, cfg *config.Config) *AccountPerformanceService {
	s := NewAccountPerformanceService(repo)
	// The publisher may also configure a regional file. Runtime role already
	// excludes subscriber gateways; the control plane must keep evaluating.
	if cfg.RunsBackgroundJobs() {
		s.Start()
	}
	return s
}

func ProvideGeminiMessagesCompatService(accountRepo AccountRepository, groupRepo GroupRepository, cache GatewayCache,
	snapshot *SchedulerSnapshotService, tokens *GeminiTokenProvider, limits *RateLimitService,
	upstream HTTPUpstream, antigravity *AntigravityGatewayService, cfg *config.Config, openAI *OpenAIGatewayService) *GeminiMessagesCompatService {
	s := NewGeminiMessagesCompatService(accountRepo, groupRepo, cache, snapshot, tokens, limits, upstream, antigravity, cfg)
	s.upstreamBridge = openAI
	return s
}

// ProvideUsageService uses the existing timing wheel so daily publication also
// runs after a restart. Publication is serialized by the database across nodes.
func ProvideUsageService(repo UsageLogRepository, users UserRepository, client *dbent.Client, invalidator APIKeyAuthCacheInvalidator, cfg *config.Config, wheel *TimingWheelService) *UsageService {
	s := NewUsageService(repo, users, client, invalidator)
	s.discountDisabled = cfg != nil && cfg.RunMode == config.RunModeSimple
	if pub, ok := repo.(discountPublisher); ok && !s.discountDisabled && wheel != nil {
		refresh := func() {
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			status, err := pub.DiscountStatus(ctx)
			if err == nil && status.Enabled && (status.EndsAt == nil || !status.EndsAt.After(time.Now())) {
				_, err = pub.PublishDiscount(ctx, nil)
			}
			if err != nil {
				logger.LegacyPrintf("service.usage_discount", "daily publication check failed: %T", err)
			}
		}
		wheel.Schedule("usage-discount-initial", time.Second, refresh)
		wheel.ScheduleRecurring("usage-discount-daily", time.Minute, refresh)
	}
	return s
}
