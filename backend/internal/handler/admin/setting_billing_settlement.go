package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GetBillingSettlement returns the effective units and configured USD-to-CNY rate.
// GET /api/v1/admin/settings/billing-settlement
func (h *SettingHandler) GetBillingSettlement(c *gin.Context) {
	cfg, err := h.settingService.ReadBillingSettlement(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, cfg)
}

// UpdateBillingSettlement replaces the billing configuration as one document.
// PUT /api/v1/admin/settings/billing-settlement
func (h *SettingHandler) UpdateBillingSettlement(c *gin.Context) {
	var req struct {
		Currency     string   `json:"billing_settlement_currency" binding:"required"`
		USDToCNYRate *float64 `json:"billing_usd_to_cny_rate" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid billing settlement settings: "+err.Error())
		return
	}
	cfg := service.BillingSettlementConfig{Currency: req.Currency, USDToCNYRate: *req.USDToCNYRate}
	if err := h.settingService.UpdateBillingSettlement(c.Request.Context(), cfg); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, cfg)
}
