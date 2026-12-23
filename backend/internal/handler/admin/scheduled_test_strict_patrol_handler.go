package admin

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GetStrictQualityPatrol GET /admin/account-quality-strict-patrol
func (h *ScheduledTestHandler) GetStrictQualityPatrol(c *gin.Context) {
	cfg, err := h.scheduledTestSvc.GetStrictQualityPatrol(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Failed to load strict quality patrol configuration")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

// UpdateStrictQualityPatrol PUT /admin/account-quality-strict-patrol
func (h *ScheduledTestHandler) UpdateStrictQualityPatrol(c *gin.Context) {
	var req service.StrictQualityPatrolConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	cfg, err := h.scheduledTestSvc.UpdateStrictQualityPatrol(c.Request.Context(), &req)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, cfg)
}
