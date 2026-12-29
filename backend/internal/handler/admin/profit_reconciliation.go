package admin

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ChannelHandler) startReconciliation(ctx context.Context) {
	h.providerWG.Add(1)
	go func() {
		defer h.providerWG.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				if err := h.channelService.ScheduleReconciliation(ctx, now, h.billingService); err != nil {
					slog.Error("daily profit reconciliation failed", "error", err)
				}
			}
		}
	}()
}

func (h *ChannelHandler) ProfitReconciliation(c *gin.Context) {
	day, err := time.ParseInLocation(time.DateOnly, c.Query("day"), service.ProfitConsumptionLocation())
	today, _ := service.ProfitConsumptionDay(time.Now())
	if err != nil || day.Year() < 1 || !day.Before(today) {
		response.BadRequest(c, "day must be a completed Shanghai date (YYYY-MM-DD)")
		return
	}
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodPost {
		if err = h.channelService.RunReconciliation(ctx, day, false, h.billingService); response.ErrorFrom(c, err) {
			return
		}
	}
	report, err := h.channelService.Reconciliation(ctx, day)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, report)
}

func (h *ChannelHandler) ReconciliationSettings(c *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "enabled is required")
		return
	}
	if err := h.channelService.SetReconciliationEnabled(c.Request.Context(), *req.Enabled); response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, req)
}
