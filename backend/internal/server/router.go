package server

import (
	"context"
	"log"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/drain"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/web"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const frameSrcRefreshTimeout = 5 * time.Second

// SetupRouter 配置路由器中间件和路由
func SetupRouter(
	r *gin.Engine,
	handlers *handler.Handlers,
	jwtAuth middleware2.JWTAuthMiddleware,
	optionalJWTAuth middleware2.OptionalJWTAuthMiddleware,
	adminAuth middleware2.AdminAuthMiddleware,
	apiKeyAuth middleware2.APIKeyAuthMiddleware,
	auditLog middleware2.AuditLogMiddleware,
	stepUpAuth middleware2.StepUpAuthMiddleware,
	apiKeyService *service.APIKeyService,
	subscriptionService *service.SubscriptionService,
	opsService *service.OpsService,
	settingService *service.SettingService,
	compositeResolver *service.CompositeRouteResolver,
	cfg *config.Config,
	redisClient *redis.Client,
) *gin.Engine {
	middleware2.SetIngressRejectRecorder(opsService)
	// 缓存 iframe 页面的 origin 列表，用于动态注入 CSP frame-src
	var cachedFrameOrigins atomic.Pointer[[]string]
	emptyOrigins := []string{}
	cachedFrameOrigins.Store(&emptyOrigins)

	refreshFrameOrigins := func() {
		ctx, cancel := context.WithTimeout(context.Background(), frameSrcRefreshTimeout)
		defer cancel()
		origins, err := settingService.GetFrameSrcOrigins(ctx)
		if err != nil {
			// 获取失败时保留已有缓存，避免 frame-src 被意外清空
			return
		}
		if apiKeyService != nil && apiKeyService.AppOAuth != nil {
			origins = append(origins, apiKeyService.AppOAuth.FrameOrigins(ctx)...)
		}
		cachedFrameOrigins.Store(&origins)
	}
	refreshFrameOrigins() // 启动时初始化
	var nextFrameRefresh atomic.Int64

	if handlers != nil && handlers.Subsite != nil {
		r.Use(middleware2.SubsiteTenant(handlers.Subsite.Service()))
	}
	// 应用中间件
	r.Use(drain.TrackWebSocketSessions())
	r.Use(middleware2.RequestLogger())
	// 将客户端 IP + UA 注入 request context，供 token 签发/会话绑定/审计日志统一读取。
	// 解析模式按请求快照：兼容开关开启时信任原始转发头，关闭时使用 server.trusted_proxies。
	r.Use(middleware2.SessionBindingContext(cfg))
	r.Use(middleware2.Logger())
	r.Use(middleware2.CORS(cfg.CORS))
	r.Use(middleware2.SecurityHeaders(cfg.Security.CSP, func() []string {
		if next, now := nextFrameRefresh.Load(), time.Now().Unix(); now >= next && nextFrameRefresh.CompareAndSwap(next, now+30) {
			go refreshFrameOrigins()
		}
		if p := cachedFrameOrigins.Load(); p != nil {
			return *p
		}
		return nil
	}))
	r.Use(middleware2.ServerTiming(cfg.Server.EnableServerTiming))
	// Run before embedded HTML and business handlers. Verified serverless IPs
	// have already been attached by SessionBindingContext.
	if settingService.IPRisk != nil {
		r.Use(settingService.IPRisk.Middleware())
	}

	// Serve embedded frontend with settings injection if available
	if cfg.RunsBackgroundJobs() && web.HasEmbeddedFrontend() {
		frontendServer, err := web.NewFrontendServer(settingService) //nolint:staticcheck // SA4023: the !embed stub always errors; embed builds can return nil
		if err != nil {                                              //nolint:staticcheck // SA4023: see above
			log.Printf("Warning: Failed to create frontend server with settings injection: %v, using legacy mode", err)
			r.Use(web.ServeEmbeddedFrontend())
			settingService.SetOnUpdateCallback(refreshFrameOrigins)
		} else {
			// Register combined callback: invalidate HTML cache + refresh frame origins
			settingService.SetOnUpdateCallback(func() {
				frontendServer.InvalidateCache()
				refreshFrameOrigins()
			})
			r.Use(frontendServer.Middleware())
		}
	} else {
		settingService.SetOnUpdateCallback(refreshFrameOrigins)
	}

	// 注册路由
	registerRoutes(r, handlers, jwtAuth, optionalJWTAuth, adminAuth, apiKeyAuth, auditLog, stepUpAuth, apiKeyService, subscriptionService, opsService, settingService, compositeResolver, cfg, redisClient)

	return r
}

// registerRoutes 注册所有 HTTP 路由
func registerRoutes(
	r *gin.Engine,
	h *handler.Handlers,
	jwtAuth middleware2.JWTAuthMiddleware,
	optionalJWTAuth middleware2.OptionalJWTAuthMiddleware,
	adminAuth middleware2.AdminAuthMiddleware,
	apiKeyAuth middleware2.APIKeyAuthMiddleware,
	auditLog middleware2.AuditLogMiddleware,
	stepUpAuth middleware2.StepUpAuthMiddleware,
	apiKeyService *service.APIKeyService,
	subscriptionService *service.SubscriptionService,
	opsService *service.OpsService,
	settingService *service.SettingService,
	compositeResolver *service.CompositeRouteResolver,
	cfg *config.Config,
	redisClient *redis.Client,
) {
	// 通用路由（健康检查、状态等）
	routes.RegisterCommonRoutes(r)
	if cfg.Runtime.Role == config.RuntimeRoleGateway {
		if cfg.Runtime.RegionalSchedulerFile != "" || cfg.Runtime.RegionalAuthFile != "" {
			if cfg.Runtime.RegionalAuthFile != "" {
				r.Use(middleware2.RegionalAPIKeyAuth(apiKeyService, cfg))
			}
			// Local auth preview still cannot spend or schedule: account ownership and
			// quota leases are not implemented. Never enter primary-backed middleware.
			// Health routes above remain available.
			r.Use(func(c *gin.Context) {
				c.AbortWithStatusJSON(503, gin.H{"error": "regional gateway admission is not enabled"})
			})
		}
		// Global settings, payments, and internal worker/admin APIs stay on the
		// primary. Request replicas only expose authenticated gateway routes.
		routes.RegisterGatewayRoutes(r, h, apiKeyAuth, apiKeyService, subscriptionService, opsService, settingService, compositeResolver, cfg)
		return
	}

	// API v1
	v1 := r.Group("/api/v1")

	// 面板 API 限流器：认证接口按用户 ID、公开接口按安全客户端 IP，
	// 防止高频刷管理面接口打爆数据库（阈值可在系统设置中调整）。
	panelRateLimiter := middleware2.NewPanelRateLimiter(redisClient, settingService)

	// 注册各模块路由
	h.Auth.BindWebChatRevocation(routes.RegisterWebChat(v1, r, apiKeyService, jwtAuth, settingService, panelRateLimiter, h.Gateway, routes.ChatStorage{Redis: redisClient, Families: h.Auth.WebChatFamilies()}))
	routes.RegisterAuthRoutes(v1, h, jwtAuth, auditLog, redisClient, settingService, panelRateLimiter)
	routes.RegisterTeamRoutes(v1, h, jwtAuth, optionalJWTAuth, auditLog, settingService, panelRateLimiter)
	if h.PelicanShowcase != nil {
		h.PelicanShowcase.BindGateway(r, cfg.TrustForwardedIPForAPIKeyACL())
	}
	routes.RegisterUserRoutes(v1, h, jwtAuth, auditLog, settingService, panelRateLimiter)
	if h.Supplier != nil {
		supplier := v1.Group("/supplier")
		supplier.Use(gin.HandlerFunc(jwtAuth), h.Supplier.Scope())
		supplier.GET("/me", h.Supplier.Me)
		supplier.GET("/overview", h.Supplier.Overview)
		supplier.GET("/account-proxies", h.Supplier.ProxyOptions)
		supplier.POST("/accounts/full", h.Supplier.CreateFull)
		supplier.GET("/accounts/:id", h.Supplier.Detail)
		supplier.PATCH("/accounts/:id", h.Supplier.EditFull)
		supplier.POST("/accounts/:id/test", h.Supplier.TestConnection)
		supplier.POST("/accounts", h.Supplier.Import)
		supplier.PUT("/accounts/:id", h.Supplier.Update)
		supplier.DELETE("/accounts/:id", h.Supplier.Delete)
		supplier.GET("/billing", h.Supplier.Billing)
		supplier.GET("/rate-changes", h.Supplier.Rates)
		supplier.GET("/accounts", h.Supplier.Accounts)
		supplier.GET("/usage", h.Supplier.Usage)
		supplier.POST("/accounts/accept-rates", h.Supplier.AcceptAllRates)
		supplier.POST("/accounts/:id/accept-rate", h.Supplier.AcceptRate)
		supplier.GET("/prices", h.Supplier.Prices)
		supplier.GET("/rate-products", h.Supplier.RateProducts)
	}
	handler.RegisterSubsiteRoutes(v1, h.Subsite, jwtAuth, auditLog, settingService, panelRateLimiter)
	routes.RegisterModelPlazaRoutes(v1, h, optionalJWTAuth, settingService, panelRateLimiter)
	routes.RegisterPublicPelicanShowcaseRoutes(v1, h, apiKeyAuth, panelRateLimiter)
	routes.RegisterPublicTransitRoutes(r, v1, h, panelRateLimiter)
	routes.RegisterAdminRoutes(v1, h, adminAuth, auditLog, stepUpAuth, settingService, panelRateLimiter)
	routes.RegisterMCPRoutes(v1, h, auditLog, stepUpAuth, settingService, panelRateLimiter, cfg.CORS.AllowedOrigins, redisClient)
	routes.RegisterMCPOAuthRoutes(r, v1, h, redisClient)
	if apiKeyService != nil {
		routes.RegisterAppOAuth(v1, apiKeyService.AppOAuth, h, jwtAuth, adminAuth, auditLog, stepUpAuth, settingService, panelRateLimiter, redisClient)
	}
	routes.RegisterGatewayRoutes(r, h, apiKeyAuth, apiKeyService, subscriptionService, opsService, settingService, compositeResolver, cfg)
	routes.RegisterPaymentRoutes(v1, h.Payment, h.PaymentWebhook, h.Admin.Payment, jwtAuth, adminAuth, auditLog, settingService, panelRateLimiter, redisClient)

	handler.RegisterPageRoutes(v1, cfg.Pricing.DataDir, gin.HandlerFunc(jwtAuth), gin.HandlerFunc(adminAuth), settingService)
}
