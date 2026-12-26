package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"

	"github.com/gin-gonic/gin"
)

type updateRequestFailoverSettingsRequest struct {
	Enabled                      *bool `json:"enabled"`
	FirstOutputSeconds           *int  `json:"first_output_seconds"`
	HighEffortFirstOutputSeconds *int  `json:"high_effort_first_output_seconds"`
	MaxTimeoutSwitches           *int  `json:"max_timeout_switches"`
}

// GetRequestFailoverSettings returns when a request moves to another account.
// GET /api/v1/admin/settings/request-failover
func (h *SettingHandler) GetRequestFailoverSettings(c *gin.Context) {
	settings, err := h.settingService.GetRequestFailoverSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, settings)
}

// UpdateRequestFailoverSettings saves the setting. Fields that are left out
// keep their current value.
// PUT /api/v1/admin/settings/request-failover
func (h *SettingHandler) UpdateRequestFailoverSettings(c *gin.Context) {
	var req updateRequestFailoverSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	settings, err := h.settingService.GetRequestFailoverSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if req.Enabled != nil {
		settings.Enabled = *req.Enabled
	}
	if req.FirstOutputSeconds != nil {
		settings.FirstOutputSeconds = *req.FirstOutputSeconds
	}
	if req.HighEffortFirstOutputSeconds != nil {
		settings.HighEffortFirstOutputSeconds = *req.HighEffortFirstOutputSeconds
	}
	if req.MaxTimeoutSwitches != nil {
		settings.MaxTimeoutSwitches = *req.MaxTimeoutSwitches
	}
	if err := h.settingService.SetRequestFailoverSettings(c.Request.Context(), *settings); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, settings)
}
