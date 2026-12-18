package handler

import (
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
