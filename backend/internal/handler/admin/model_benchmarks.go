package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ChannelHandler) BenchmarksStatus(c *gin.Context) {
	result, err := h.pricingService.BenchmarksStatus(c.Request.Context())
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *ChannelHandler) ConfigureBenchmarks(c *gin.Context) {
	var req struct {
		Revision       *int64 `json:"revision" binding:"required"`
		SourceKind     string `json:"source_kind"`
		URL            string `json:"url"`
		APIKey         string `json:"api_key"`
		ClearAPIKey    bool   `json:"clear_api_key"`
		CheckMinutes   int    `json:"check_minutes"`
		ResetToBundled bool   `json:"reset_to_bundled"`
	}
	if _, ok := catalogInput(c, &req); !ok {
		return
	}
	result, err := h.pricingService.ConfigureBenchmarks(c.Request.Context(), service.BenchmarkConfigureInput{
		Revision:       *req.Revision,
		SourceKind:     req.SourceKind,
		URL:            req.URL,
		APIKey:         req.APIKey,
		ClearAPIKey:    req.ClearAPIKey,
		CheckMinutes:   req.CheckMinutes,
		ResetToBundled: req.ResetToBundled,
	})
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *ChannelHandler) SyncBenchmarks(c *gin.Context) {
	var req struct {
		Revision *int64 `json:"revision" binding:"required"`
	}
	if _, ok := catalogInput(c, &req); !ok {
		return
	}
	result, err := h.pricingService.SyncBenchmarks(c.Request.Context(), *req.Revision)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}
