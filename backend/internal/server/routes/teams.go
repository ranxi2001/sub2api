package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// RegisterTeamRoutes mounts user-facing team collaboration endpoints (`/api/v1/teams*`).
func RegisterTeamRoutes(
	v1 *gin.RouterGroup,
	h *handler.Handlers,
	jwtAuth middleware.JWTAuthMiddleware,
	optionalJWTAuth middleware.OptionalJWTAuthMiddleware,
	auditLog middleware.AuditLogMiddleware,
	settingService *service.SettingService,
	panelRateLimiter *middleware.PanelRateLimiter,
) {
	if v1 == nil || h == nil || h.Team == nil {
		return
	}

	// Optional-auth invitation preview for `/teams/invite/:token` landing UX.
	preview := v1.Group("/teams")
	if panelRateLimiter != nil {
		preview.Use(panelRateLimiter.Heavy())
	}
	if optionalJWTAuth != nil {
		preview.Use(gin.HandlerFunc(optionalJWTAuth))
	}
	if settingService != nil {
		preview.Use(middleware.BackendModeUserGuard(settingService))
	}
	if panelRateLimiter != nil {
		preview.Use(panelRateLimiter.Global())
	}
	preview.GET("/invitations/preview", h.Team.GetInvitationPreview)

	// Authenticated team management routes (interactive JWT; uak_ rejected at middleware + handler).
	teams := v1.Group("/teams")
	if jwtAuth != nil {
		teams.Use(gin.HandlerFunc(jwtAuth))
	}
	if settingService != nil {
		teams.Use(middleware.BackendModeUserGuard(settingService))
	}
	if panelRateLimiter != nil {
		teams.Use(panelRateLimiter.Global())
	}
	if auditLog != nil {
		teams.Use(gin.HandlerFunc(auditLog))
	}

	keyVerifyLimit := gin.HandlerFunc(func(c *gin.Context) { c.Next() })
	heavyLimit := gin.HandlerFunc(func(c *gin.Context) { c.Next() })
	if panelRateLimiter != nil {
		keyVerifyLimit = panelRateLimiter.Heavy()
		heavyLimit = panelRateLimiter.Heavy()
	}

	// Team listing & creation
	teams.GET("", h.Team.ListMyTeams)
	teams.POST("", h.Team.CreateTeam)

	// User's invitations
	teams.GET("/invitations/mine", h.Team.ListMyInvitations)
	teams.POST("/invitations/accept", h.Team.AcceptInvitation)
	teams.POST("/invitations/:invite_id/accept", h.Team.AcceptInvitationByID)
	teams.POST("/invitations/:invite_id/decline", h.Team.DeclineInvitation)

	// Team CRUD & lifecycle
	teams.GET("/:id", h.Team.GetTeamDetail)
	teams.PATCH("/:id", h.Team.UpdateTeam)
	teams.DELETE("/:id", keyVerifyLimit, h.Team.DissolveTeam)

	// Team wallet
	teams.GET("/:id/wallet/preview", h.Team.WalletPreview)
	teams.GET("/:id/wallet/deposit/preview", h.Team.DepositPreview)
	teams.POST("/:id/wallet/deposit", keyVerifyLimit, h.Team.DepositToTeam)
	teams.POST("/:id/wallet/withdraw", keyVerifyLimit, h.Team.WithdrawFromTeam)
	teams.GET("/:id/wallet/ledger", heavyLimit, h.Team.ListWalletLedger)

	// Members & ownership
	teams.GET("/:id/members", h.Team.ListMembers)
	teams.PATCH("/:id/members/:user_id", h.Team.UpdateMember)
	teams.POST("/:id/members/:user_id/reset-quota", h.Team.ResetMemberQuota)
	teams.DELETE("/:id/members/:user_id", h.Team.RemoveMember)
	teams.POST("/:id/leave", h.Team.LeaveTeam)
	teams.POST("/:id/transfer-ownership", keyVerifyLimit, h.Team.TransferOwnership)

	// Manager-only audit trail and attention list
	teams.GET("/:id/activity", h.Team.ListActivity)
	teams.GET("/:id/attention", h.Team.Attention)

	// Membership-scoped access requests and one-time key pickup
	teams.GET("/:id/requests", h.Team.ListAccess)
	teams.POST("/:id/requests", heavyLimit, h.Team.CreateAccess)
	teams.POST("/:id/requests/:request_id/decision", h.Team.DecideAccess)
	teams.POST("/:id/requests/:request_id/claim", keyVerifyLimit, h.Team.ClaimKey)

	// Team invitations management
	teams.GET("/:id/invitations", h.Team.ListTeamInvitations)
	teams.POST("/:id/invitations", heavyLimit, h.Team.CreateInvitation)
	teams.DELETE("/:id/invitations/:invite_id", h.Team.RevokeInvitation)

	// Team usage logs, summary & per-member breakdown
	teams.GET("/:id/usage", heavyLimit, h.Team.GetTeamUsage)
	teams.GET("/:id/usage/summary", heavyLimit, h.Team.GetTeamUsageSummary)
	teams.GET("/:id/usage/members", heavyLimit, h.Team.GetTeamMemberUsageBreakdown)

	// Team API keys (scoped to team membership & role; owner/admin manage all, member manages own if allowed)
	teams.GET("/:id/api-keys", h.Team.Keys)
	teams.POST("/:id/api-keys", keyVerifyLimit, h.Team.CreateKey)
	teams.DELETE("/:id/api-keys/:key_id", h.Team.DeleteKey)
	teams.PUT("/:id/api-keys/:key_id", keyVerifyLimit, h.Team.UpdateKey)
}
