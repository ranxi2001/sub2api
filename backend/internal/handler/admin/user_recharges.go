package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"time"
)

func (h *ChannelHandler) ListUserRecharges(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	from, e1 := time.Parse(time.RFC3339, c.Query("from"))
	until, e2 := time.Parse(time.RFC3339, c.Query("until"))
	page, size := response.ParsePagination(c)
	f := service.UserRechargeFilter{From: from, Until: until, Search: c.Query("search"), Source: c.Query("source"), Method: c.Query("method"), Page: page, PageSize: size}
	if e1 != nil || e2 != nil || service.ValidateUserRechargeFilter(&f) != nil {
		response.ErrorFrom(c, service.ErrUserRechargeFilter)
		return
	}
	repo, ok := h.upstreamChannelRepo(c)
	if !ok {
		return
	}
	reader, ok := repo.(service.UserRechargeRepository)
	if !ok {
		response.Error(c, 503, "User recharge history unavailable")
		return
	}
	out, err := reader.ListUserRecharges(c.Request.Context(), f)
	if err != nil {
		response.Error(c, 503, "Unable to read user recharge history; retry")
		return
	}
	response.Success(c, out)
}
