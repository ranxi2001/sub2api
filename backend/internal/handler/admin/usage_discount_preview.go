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
	var viewer int64
	if raw, present := c.GetQuery("viewer_id"); present {
		var err error
		viewer, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || viewer <= 0 {
			response.BadRequest(c, "Invalid simulated viewer")
			return
		}
	}
	id, _ := strconv.ParseInt(c.Query("group_id"), 10, 64)
	n, _ := strconv.Atoi(c.DefaultQuery("top_n", "40"))
	if _, old := c.Request.URL.Query()["max_bps"]; old {
		response.BadRequest(c, "Use margin_reduction_bps, not price discount basis points")
		return
	}
	if _, old := c.Request.URL.Query()["margin_bps"]; old {
		response.BadRequest(c, "Margin allocation is not a gross-margin reduction")
		return
	}
	bps, _ := strconv.Atoi(c.DefaultQuery("margin_reduction_bps", strconv.Itoa(service.DefaultDiscountMarginReductionBPS)))
	in := service.UsageDiscountPreviewInput{Algorithm: c.DefaultQuery("algorithm", service.DiscountCurveReciprocal), GroupID: id, MinSpend: c.Query("min_spend"), TopN: n, MarginReductionBPS: bps}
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
	if viewer > 0 {
		projected, err := service.ProjectUsageRank(data, viewer)
		if err != nil {
			response.InternalError(c, "Private rank preview unavailable")
			return
		}
		response.Success(c, projected)
		return
	}
	response.Success(c, data)
}

// DiscountDraft persists preview preferences only. There is no enable or publish operation.
func (h *UsageHandler) DiscountDraft(c *gin.Context) {
	ctx := c.Request.Context()
	if _, scoped := service.ObserverGroupIDs(ctx); scoped {
		response.Forbidden(c, "Administrator access required")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid group")
		return
	}
	var draft service.DiscountDraft
	if c.Request.Method == "PUT" {
		if err = c.ShouldBindJSON(&draft); err != nil || draft.GroupID != id || !draft.Valid() || draft.Revision < 0 || draft.Revision >= 1<<53-1 {
			response.BadRequest(c, "Invalid draft")
			return
		}
	}
	store, err := h.usageService.DiscountDraftStore()
	if err == nil {
		if c.Request.Method == "PUT" {
			draft, err = store.SaveDiscountDraft(ctx, draft)
		} else {
			draft, err = store.LoadDiscountDraft(ctx, id)
		}
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		response.NotFound(c, "Active standard group not found")
	case errors.Is(err, service.ErrDiscountRevision):
		response.Error(c, 409, "Draft changed or group unavailable; reload before saving")
	case err != nil:
		response.InternalError(c, "Discount draft unavailable")
	default:
		c.Header("Cache-Control", "no-store")
		response.Success(c, draft)
	}
}
