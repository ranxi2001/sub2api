package handler

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type CatfkHandler struct{ shop *service.CatfkService }

func NewCatfkHandler(shop *service.CatfkService) *CatfkHandler {
	return &CatfkHandler{shop: shop}
}

func (handler *CatfkHandler) Products(c *gin.Context) {
	items, err := handler.shop.Products(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

func (handler *CatfkHandler) Quote(c *gin.Context) {
	var input service.CatfkPurchase
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid purchase")
		return
	}
	input.Coupon = strings.TrimSpace(input.Coupon)
	quote, err := handler.shop.Quote(c.Request.Context(), input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, quote)
}

func (handler *CatfkHandler) Create(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var input service.CatfkPurchase
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid product or quantity")
		return
	}
	input.Coupon = strings.TrimSpace(input.Coupon)
	payment, err := handler.shop.Create(c.Request.Context(), subject.UserID, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, payment)
}

func (handler *CatfkHandler) Check(redeem bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok {
			response.Unauthorized(c, "User not authenticated")
			return
		}
		var input struct {
			Trade string `json:"trade_no" binding:"required,max=128"`
		}
		if c.ShouldBindJSON(&input) != nil {
			response.BadRequest(c, "Invalid order")
			return
		}
		order, err := handler.shop.Check(c.Request.Context(), subject.UserID, input.Trade, redeem)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, order)
	}
}

func (handler *CatfkHandler) Checkout(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var input struct {
		Trade string `json:"trade_no" binding:"required,max=128"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid order")
		return
	}
	payment, err := handler.shop.Checkout(c.Request.Context(), subject.UserID, input.Trade)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, payment)
}

func (handler *CatfkHandler) LiandongReadiness(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, gin.H{"status": handler.shop.LiandongReadiness(c.Request.Context())})
}

func (handler *CatfkHandler) LiandongProducts(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	c.Header("Cache-Control", "no-store")
	catalog, err := handler.shop.LiandongCatalog(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, catalog)
}

func (handler *CatfkHandler) LiandongOrder(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var input struct {
		Face     int         `json:"face" binding:"required"`
		CouponID int64       `json:"coupon_id"`
		Expected json.Number `json:"expected_total" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid order")
		return
	}
	c.Header("Cache-Control", "no-store")
	result, err := handler.shop.LiandongOrderWithCoupon(c.Request.Context(), subject.UserID, input.Face, input.CouponID, input.Expected, c.Request.Host)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (handler *CatfkHandler) LiandongCheck(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var input struct {
		Trade string `json:"trade_no" binding:"required,max=128"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid order")
		return
	}
	c.Header("Cache-Control", "no-store")
	result, err := handler.shop.LiandongCheck(c.Request.Context(), subject.UserID, input.Trade)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (handler *CatfkHandler) LiandongCancel(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var input struct {
		Trade string `json:"trade_no" binding:"required,max=128"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid order")
		return
	}
	c.Header("Cache-Control", "no-store")
	result, err := handler.shop.LiandongCancel(c.Request.Context(), subject.UserID, input.Trade)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func bindOptionalLiandongProbeOverride(c *gin.Context) (*service.LiandongProbeOverride, error) {
	if c.Request.Body == nil {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var probeMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probeMap); err != nil {
		return nil, err
	}
	var override service.LiandongProbeOverride
	if err := json.Unmarshal(raw, &override); err != nil {
		return nil, err
	}
	if _, ok := probeMap["goods_map"]; ok {
		override.GoodsMapProvided = true
	}
	return &override, nil
}

func (handler *CatfkHandler) AdminLiandongProbe(c *gin.Context) {
	override, err := bindOptionalLiandongProbeOverride(c)
	if err != nil {
		response.BadRequest(c, "Invalid Liandong probe payload")
		return
	}
	c.Header("Cache-Control", "no-store")
	result := handler.shop.LiandongProbe(c.Request.Context(), override)
	response.Success(c, result)
}

func (handler *CatfkHandler) AdminLiandongSyncPricing(c *gin.Context) {
	override, err := bindOptionalLiandongProbeOverride(c)
	if err != nil {
		response.BadRequest(c, "Invalid Liandong sync payload")
		return
	}
	c.Header("Cache-Control", "no-store")
	updated, err := handler.shop.LiandongSyncPricingNow(c.Request.Context(), override)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"updated": updated})
}
