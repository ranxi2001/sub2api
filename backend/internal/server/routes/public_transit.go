package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

func RegisterPublicTransitRoutes(r *gin.Engine, v1 *gin.RouterGroup, h *handler.Handlers, limiter *middleware.PanelRateLimiter) {
	if h == nil || h.PublicTransit == nil {
		return
	}
	guard := func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
	public := r.Group("", guard, limiter.PublicIP())
	compat := v1.Group("/public/transit", guard, limiter.PublicIP())
	public.GET(service.PublicTransitWellKnownPath, h.PublicTransit.Discovery)
	public.GET(service.PublicTransitSnapshotPath, h.PublicTransit.SnapshotAuto)
	public.GET(service.PublicTransitV1SnapshotPath, h.PublicTransit.Snapshot)
	public.GET(service.PublicTransitPassiveSnapshotPath, h.PublicTransit.SnapshotV2)
	compat.GET("/snapshot", h.PublicTransit.Snapshot)
	compat.GET("/v2/snapshot", h.PublicTransit.SnapshotV2)
}
