package admin

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ScheduledTestHandler) GetProbeMonitor(c *gin.Context) {
	cfg, err := h.scheduledTestSvc.GetProbeMonitor(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Failed to load probe settings")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func (h *ScheduledTestHandler) UpdateProbeMonitor(c *gin.Context) {
	cfg := service.DefaultProbeMonitorConfig()
	if err := c.ShouldBindJSON(&cfg); err != nil {
		response.BadRequest(c, "Invalid probe settings")
		return
	}
	if err := h.scheduledTestSvc.UpdateProbeMonitor(c.Request.Context(), cfg); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	h.GetProbeMonitor(c)
}

func (h *ScheduledTestHandler) ProbeStates(c *gin.Context) {
	states, err := h.scheduledTestSvc.ProbeStates(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Failed to load probe states")
		return
	}
	c.JSON(http.StatusOK, states)
}

func (h *ScheduledTestHandler) ProbeRecords(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid plan ID")
		return
	}
	records, err := h.scheduledTestSvc.ProbeRecords(c.Request.Context(), id)
	if err != nil {
		response.NotFound(c, "Probe records unavailable")
		return
	}
	c.JSON(http.StatusOK, records)
}

func (h *ScheduledTestHandler) TriggerProbeDeep(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	if err = h.scheduledTestSvc.TriggerProbeDeep(c.Request.Context(), id); err != nil {
		response.BadRequest(c, "Probe account is unavailable or busy")
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"queued": true})
}
