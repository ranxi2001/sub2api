package routes

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// RegisterUserRoutes 注册用户相关路由（需要认证）
func RegisterUserRoutes(
	v1 *gin.RouterGroup,
	h *handler.Handlers,
	jwtAuth middleware.JWTAuthMiddleware,
	auditLog middleware.AuditLogMiddleware,
	settingService *service.SettingService,
	panelRateLimiter *middleware.PanelRateLimiter,
) {
	authenticated := v1.Group("")
	authenticated.Use(gin.HandlerFunc(jwtAuth))
	authenticated.Use(middleware.BackendModeUserGuard(settingService))
	// 面板全局按用户限流：防止单个账号高频刷接口打爆数据库
	authenticated.Use(panelRateLimiter.Global())
	// 用户管理面变更类操作入审计（含 TOTP 启用/禁用、step-up 验证、密码修改等安全事件）
	authenticated.Use(gin.HandlerFunc(auditLog))
	if h.QQBot != nil {
		bot := authenticated.Group("/user/qqbot")
		bot.GET("/binding", h.QQBot.Binding)
		bot.POST("/binding-code", panelRateLimiter.Heavy(), h.QQBot.CreateBindingCode)
		bot.POST("/binding-confirm", h.QQBot.ConfirmBinding)
	}
	if h.Lottery != nil {
		lottery := authenticated.Group("/lottery")
		lottery.Use(handler.LotteryVisitorContext)
		lottery.GET("/pools", h.Lottery.Pools)
		lottery.GET("/pools/:id/invite", h.Lottery.InviteLink)
		lottery.POST("/invitations/claim", h.Lottery.ClaimInvitation)
		lottery.POST("/pools/:id/draw", h.Lottery.Draw)
		lottery.GET("/records", h.Lottery.Records)
	}
	{
		// 用户接口
		user := authenticated.Group("/user")
		{
			user.GET("/profile", h.User.GetProfile)
			user.GET("/gift-credits", h.User.MyGifts)
			user.GET("/auto-credit", h.User.GetMyAutoCredit)
			if h.Admin != nil && h.Admin.Setting != nil {
				user.GET("/key-risks", h.Admin.Setting.GetMyKeyRisks)
				user.POST("/key-risks/:id/acknowledge", h.Admin.Setting.AcknowledgeMyKeyRisk)
			}
			if h.Admin != nil && h.Admin.PromptAudit != nil {
				user.GET("/security/summary", h.Admin.PromptAudit.MyPenaltySummary)
				user.GET("/security/events", h.Admin.PromptAudit.MyPenaltyEvents)
				user.GET("/security/events/:id", h.Admin.PromptAudit.MyPenaltyEvent)
			}
			if h.MCPOAuth != nil {
				user.GET("/mcp/config", h.MCPOAuth.ConnectionConfig)
				user.GET("/mcp/grants", h.MCPOAuth.ListGrants)
				user.DELETE("/mcp/grants/:id", h.MCPOAuth.RevokeGrant)
				user.GET("/mcp/authorize", h.MCPOAuth.Preview)
				user.POST("/mcp/authorize", h.MCPOAuth.Decide)
			}
			user.PUT("/password", h.User.ChangePassword)
			user.PUT("", h.User.UpdateProfile)
			user.GET("/aff", h.User.GetAffiliate)
			user.POST("/aff/transfer", h.User.TransferAffiliateQuota)
			user.GET("/aff/agent/groups", h.User.GetMyAgentGroupRates)
			user.PUT("/aff/agent/groups/:group_id/rate", h.User.UpdateMyAgentSellMultiplier)
			user.GET("/aff/agent/settlements", h.User.GetMyAgentSettlements)
			user.GET("/aff/agent/totals", h.User.GetMyAgentTotals)
			user.POST("/account-bindings/email/send-code", h.User.SendEmailBindingCode)
			user.POST("/account-bindings/email", h.User.BindEmailIdentity)
			user.DELETE("/account-bindings/:provider", h.User.UnbindIdentity)
			user.POST("/auth-identities/bind/start", h.User.StartIdentityBinding)
			user.GET("/api-keys/:id/usage/daily", panelRateLimiter.Heavy(), h.Usage.GetMyAPIKeyDailyUsage)
			user.GET("/platform-quotas", h.User.GetMyPlatformQuotas)

			// 通知邮箱管理
			notifyEmail := user.Group("/notify-email")
			{
				notifyEmail.POST("/send-code", h.User.SendNotifyEmailCode)
				notifyEmail.POST("/verify", h.User.VerifyNotifyEmail)
				notifyEmail.PUT("/toggle", h.User.ToggleNotifyEmail)
				notifyEmail.DELETE("", h.User.RemoveNotifyEmail)
			}

			// TOTP 双因素认证
			totp := user.Group("/totp")
			{
				totp.GET("/status", h.Totp.GetStatus)
				totp.GET("/verification-method", h.Totp.GetVerificationMethod)
				totp.POST("/send-code", h.Totp.SendVerifyCode)
				totp.POST("/setup", h.Totp.InitiateSetup)
				totp.POST("/enable", h.Totp.Enable)
				totp.POST("/disable", h.Totp.Disable)
				// 敏感操作二次验证：授予当前会话一段时间的 step-up 权限
				totp.POST("/step-up", h.Totp.StepUp)
			}

			passkeys := user.Group("/passkeys")
			{
				passkeys.GET("", h.Passkey.List)
				passkeys.POST("/register/begin", h.Passkey.BeginRegistration)
				passkeys.POST("/register/finish", h.Passkey.FinishRegistration)
				passkeys.PATCH("/:id", h.Passkey.Rename)
				passkeys.DELETE("/:id", h.Passkey.Delete)
			}
		}

		// API Key管理
		keys := authenticated.Group("/keys")
		{
			keys.GET("", func(c *gin.Context) {
				if strings.EqualFold(strings.TrimSpace(c.Query("sort_by")), "usage") {
					panelRateLimiter.Heavy()(c)
					return
				}
				c.Next()
			}, h.APIKey.List)
			// 必须在动态 /:id 路由之前注册，避免被参数路由吞掉。
			keys.GET("/concurrency", h.APIKey.GetConcurrencyQueue)
			keys.GET("/:id", h.APIKey.GetByID)
			keys.POST("", h.APIKey.Create)
			keys.PUT("/:id", h.APIKey.Update)
			keys.DELETE("/:id", h.APIKey.Delete)
		}

		// 用户可用分组（非管理员接口）
		groups := authenticated.Group("/groups")
		{
			groups.GET("/available", h.APIKey.GetAvailableGroups)
			groups.GET("/rates", h.APIKey.GetUserGroupRates)
		}

		// 用户可用渠道（非管理员接口）
		channels := authenticated.Group("/channels")
		{
			channels.GET("/available", h.AvailableChannel.List)
		}

		// Video history is session-owned metadata, with bounded reads and no
		// generation or billing action exposed through the panel.
		videos := authenticated.Group("/video-tasks")
		videos.Use(panelRateLimiter.Heavy())
		videos.GET("", h.VideoTask.List)
		videos.GET("/keys", h.VideoTask.Keys)
		videos.GET("/:id", h.VideoTask.Get)
		videos.GET("/:id/outputs/:output/content", h.VideoTask.Content)

		// 使用记录（聚合统计属重查询，叠加更严格的按用户限流）
		usage := authenticated.Group("/usage")
		usage.Use(panelRateLimiter.Heavy())
		{
			usage.GET("", h.Usage.List)
			usage.POST("/settled-debits", h.Usage.SettledDebits)
			usage.GET("/errors", h.Usage.ListErrors)
			usage.GET("/errors/:id", h.Usage.GetErrorDetail)
			usage.GET("/:id", h.Usage.GetByID)
			usage.GET("/filter-options", h.Usage.ObserverFilterOptions)
			usage.GET("/stats", h.Usage.Stats)
			// User dashboard endpoints
			usage.GET("/dashboard/stats", h.Usage.DashboardStats)
			usage.GET("/dashboard/trend", h.Usage.DashboardTrend)
			usage.GET("/dashboard/models", h.Usage.DashboardModels)
			usage.GET("/dashboard/snapshot-v2", h.Usage.DashboardSnapshotV2)
			usage.POST("/dashboard/api-keys-usage", h.Usage.DashboardAPIKeysUsage)
		}

		// 公告（用户可见）
		announcements := authenticated.Group("/announcements")
		{
			announcements.GET("", h.Announcement.List)
			announcements.POST("/:id/read", h.Announcement.MarkRead)
		}

		// 网站工单（关闭时 service 返回 SUPPORT_TICKET_DISABLED）
		tickets := authenticated.Group("/support-tickets")
		{
			tickets.GET("", h.SupportTicket.List)
			tickets.POST("", h.SupportTicket.Create)
			tickets.GET("/summary", h.SupportTicket.Summary)
			tickets.POST("/attachments", h.SupportTicket.UploadAttachment)
			tickets.GET("/attachments/:attachmentId", h.SupportTicket.AttachmentContent)
			tickets.DELETE("/attachments/:attachmentId", h.SupportTicket.DeleteAttachment)
			tickets.GET("/:id", h.SupportTicket.Get)
			tickets.POST("/:id/messages", h.SupportTicket.Reply)
			tickets.POST("/:id/close", h.SupportTicket.Close)
			tickets.POST("/:id/reopen", h.SupportTicket.Reopen)
		}

		if shop := h.Catfk; shop != nil {
			catfk := authenticated.Group("/catfk")
			catfk.GET("/products", shop.Products)
			catfk.POST("/quote", panelRateLimiter.Heavy(), shop.Quote)
			catfk.POST("/order", panelRateLimiter.Heavy(), shop.Create)
			catfk.POST("/checkout", panelRateLimiter.Heavy(), shop.Checkout)
			catfk.POST("/query", shop.Check(false))
			catfk.POST("/redeem", panelRateLimiter.Heavy(), shop.Check(true))

			ld := authenticated.Group("/liandong")
			ld.GET("/products", shop.LiandongProducts)
			ld.POST("/readiness", shop.LiandongReadiness)
			ld.POST("/order", panelRateLimiter.Heavy(), shop.LiandongOrder)
			ld.POST("/check", shop.LiandongCheck)
			ld.POST("/cancel", panelRateLimiter.Heavy(), shop.LiandongCancel)
		}

		// 卡密兑换
		redeem := authenticated.Group("/redeem")
		{
			redeem.POST("", h.Redeem.Redeem)
			redeem.GET("/history", h.Redeem.GetHistory)
		}

		// 用户订阅
		subscriptions := authenticated.Group("/subscriptions")
		{
			subscriptions.GET("", h.Subscription.List)
			subscriptions.GET("/active", h.Subscription.GetActive)
			subscriptions.GET("/progress", h.Subscription.GetProgress)
			subscriptions.GET("/summary", h.Subscription.GetSummary)
		}

		// 渠道监控（用户只读）
		monitors := authenticated.Group("/channel-monitors")
		{
			monitors.GET("", h.ChannelMonitor.List)
			monitors.GET("/:id/status", h.ChannelMonitor.GetStatus)
		}

		// 鹈鹕测智。自测只对登录用户提供，独立于对外只读 API。
		showcase := authenticated.Group("/pelican-showcase")
		{
			showcase.GET("", h.PelicanShowcase.List)
			showcase.GET("/items/:id", h.PelicanShowcase.GetItem)
			self := showcase.Group("/self-tests")
			self.GET("/options", h.PelicanShowcase.SelfOptions)
			self.GET("/questions", h.PelicanShowcase.SelfQuestions)
			self.PUT("/questions", panelRateLimiter.Heavy(), h.PelicanShowcase.SelfQuestions)
			self.POST("/quote", panelRateLimiter.Heavy(), h.PelicanShowcase.SelfQuote)
			self.POST("", panelRateLimiter.Heavy(), h.PelicanShowcase.StartSelf)
			self.GET("", h.PelicanShowcase.SelfList)
			self.GET("/items/:id", h.PelicanShowcase.SelfList)
			self.GET("/mine", h.PelicanShowcase.SelfMine)
			self.GET("/mine/:id", h.PelicanShowcase.SelfMine)
			self.PUT("/mine/:id/visibility", panelRateLimiter.Heavy(), h.PelicanShowcase.SelfVisibility)
		}

		// V2 passive views require feature on + mode=v2.
		monitorV2 := authenticated.Group("/channel-monitor-v2")
		monitorV2.Use(panelRateLimiter.Heavy())
		monitorV2.Use(channelMonitorModeV2Guard(settingService))
		{
			monitorV2.GET("/dimensions", h.ChannelMonitorV2.Dimensions)
			monitorV2.GET("/snapshot", h.ChannelMonitorV2.Snapshot)
			monitorV2.GET("/models", h.ChannelMonitorV2.Models)
			monitorV2.GET("/matrix", h.ChannelMonitorV2.Matrix)
			monitorV2.GET("/errors", h.ChannelMonitorV2.Errors)
			monitorV2.GET("/users", h.ChannelMonitorV2.Users)
		}

		// V3 component status page requires feature on + mode=v3.
		monitorV3 := authenticated.Group("/channel-monitor-v3")
		monitorV3.Use(panelRateLimiter.Heavy())
		monitorV3.Use(channelMonitorModeV3Guard(settingService))
		{
			monitorV3.GET("/status", h.ChannelMonitorV3.Status)
			monitorV3.GET("/incidents", h.ChannelMonitorV3.Incidents)
		}
	}
}
