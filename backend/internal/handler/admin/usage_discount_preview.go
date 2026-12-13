package admin

import (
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
	in := service.UsageDiscountPreviewInput{Algorithm: c.DefaultQuery("algorithm", service.DiscountCurveReciprocal), MinSpend: c.Query("min_spend"), TopN: n, MarginReductionBPS: bps}
	// Send large batches as JSON so they never depend on URL length limits.
	if c.Request.Method == "POST" {
		in = service.UsageDiscountPreviewInput{}
		if err := c.ShouldBindJSON(&in); err != nil {
			response.BadRequest(c, "Invalid preview settings")
			return
		}
	}
	if !in.Valid() {
		response.BadRequest(c, "Invalid minimum spend, top N or maximum discount")
		return
	}
	data, err := h.usageService.PreviewUsageDiscount(c.Request.Context(), in)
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

// DiscountDraft persists the single site-wide preview preferences only.
// Only the separate status endpoint can change billing.
func (h *UsageHandler) DiscountDraft(c *gin.Context) {
	ctx := c.Request.Context()
	if _, scoped := service.ObserverGroupIDs(ctx); scoped {
		response.Forbidden(c, "Administrator access required")
		return
	}
	var draft service.DiscountDraft
	if c.Request.Method == "PUT" {
		if err := c.ShouldBindJSON(&draft); err != nil || !draft.Valid() || draft.Revision < 0 || draft.Revision >= 1<<53-1 {
			response.BadRequest(c, "Invalid draft")
			return
		}
	}
	store, err := h.usageService.DiscountDraftStore()
	if err == nil {
		if c.Request.Method == "PUT" {
			draft, err = store.SaveDiscountDraft(ctx, draft)
		} else {
			draft, err = store.LoadDiscountDraft(ctx)
		}
	}
	switch {
	case errors.Is(err, service.ErrDiscountRevision):
		response.Error(c, 409, "Draft changed; reload before saving")
	case err != nil:
		response.InternalError(c, "Discount draft unavailable")
	default:
		c.Header("Cache-Control", "no-store")
		response.Success(c, draft)
	}
}

func (h *UsageHandler) DiscountStatus(c *gin.Context) {
	ctx := c.Request.Context()
	if _, scoped := service.ObserverGroupIDs(ctx); scoped {
		response.Forbidden(c, "Administrator access required")
		return
	}
	var action *service.DiscountAction
	if c.Request.Method == "PUT" {
		action = &service.DiscountAction{}
		if err := c.ShouldBindJSON(action); err != nil || action.Enabled == nil || action.Revision < 0 || (*action.Enabled && action.DraftRevision < 1) {
			response.BadRequest(c, "Invalid discount publication")
			return
		}
	}
	c.Header("Cache-Control", "no-store")
	status, err := h.usageService.DiscountStatus(ctx, action)
	switch {
	case errors.Is(err, service.ErrDiscountRevision):
		response.Error(c, 409, "Rules changed; reload before publishing")
	case err != nil:
		response.InternalError(c, "Discount publication unavailable")
	default:
		response.Success(c, status)
	}
}
