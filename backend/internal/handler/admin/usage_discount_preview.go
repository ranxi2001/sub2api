package admin

import (
	"database/sql"
	"errors"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *UsageHandler) PreviewUsageDiscount(c *gin.Context) {
	if _, scoped := service.ObserverGroupIDs(c.Request.Context()); scoped {
		response.Forbidden(c, "Administrator access required")
		return
	}
	id, _ := strconv.ParseInt(c.Query("group_id"), 10, 64)
	n, _ := strconv.Atoi(c.DefaultQuery("top_n", "40"))
	bps, _ := strconv.Atoi(c.DefaultQuery("max_bps", "1000"))
	in := service.UsageDiscountPreviewInput{GroupID: id, MinSpend: c.Query("min_spend"), TopN: n, MaxBPS: bps}
	if !in.Valid() {
		response.BadRequest(c, "Invalid group, minimum spend, top N or maximum discount")
		return
	}
	data, err := h.usageService.PreviewUsageDiscount(c.Request.Context(), in)
	if errors.Is(err, sql.ErrNoRows) {
		response.NotFound(c, "Active standard group not found")
		return
	}
	if err != nil {
		response.InternalError(c, "Usage discount preview unavailable")
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, data)
}
