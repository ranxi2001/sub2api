package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
)

func (h *ChannelHandler) PriceCatalog(c *gin.Context) {
	result, err := h.pricingService.PriceCatalog(c.Request.Context(), h.billingService)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}
func catalogInput(c *gin.Context, input any) (int64, bool) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "Administrator identity required")
		return 0, false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(input); err != nil {
		response.BadRequest(c, "Invalid price catalog request")
		return 0, false
	}
	return subject.UserID, true
}
func catalogSaved(c *gin.Context, err error) {
	if !response.ErrorFrom(c, err) {
		response.Success(c, gin.H{"saved": true})
	}
}
func (h *ChannelHandler) ConfigurePriceCatalog(c *gin.Context) {
	var req struct {
		Revision *int64 `json:"revision" binding:"required"`
		URL      string `json:"url"`
		Minutes  int    `json:"minutes"`
	}
	if actor, ok := catalogInput(c, &req); ok {
		catalogSaved(c, h.pricingService.ConfigurePriceCatalog(c.Request.Context(), *req.Revision, actor, req.URL, req.Minutes))
	}
}
func (h *ChannelHandler) EditPriceCatalog(c *gin.Context) {
	var req service.CatalogEdit
	if actor, ok := catalogInput(c, &req); ok {
		catalogSaved(c, h.pricingService.EditPriceCatalog(c.Request.Context(), actor, req, h.billingService))
	}
}
func (h *ChannelHandler) CheckPriceCatalog(c *gin.Context) {
	var req struct {
		Revision *int64 `json:"revision" binding:"required"`
	}
	if actor, ok := catalogInput(c, &req); ok {
		catalogSaved(c, h.pricingService.CheckPriceCatalog(c.Request.Context(), *req.Revision, actor))
	}
}
func (h *ChannelHandler) ApplyPriceCatalog(c *gin.Context) {
	var req struct {
		Revision   *int64            `json:"revision" binding:"required"`
		Hash       string            `json:"hash" binding:"required"`
		Selections map[string]string `json:"selections" binding:"required"`
	}
	if actor, ok := catalogInput(c, &req); ok {
		catalogSaved(c, h.pricingService.ApplyPriceCatalog(c.Request.Context(), *req.Revision, actor, req.Hash, req.Selections))
	}
}

func (h *ChannelHandler) QuotePriceCatalog(c *gin.Context) {
	var req service.CatalogQuoteInput
	if _, ok := catalogInput(c, &req); !ok {
		return
	}
	if req.Currency == "" {
		if current := h.pricingService.GetIdentifiedModelPricing(req.Model); current != nil {
			req.Currency = current.OriginalCurrency()
		} else if h.billingService != nil {
			req.Currency = h.billingService.CatalogPriceCurrency(req.Model)
		}
	}
	result, err := h.billingService.QuoteCatalogPrice(c.Request.Context(), req)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, result)
}
