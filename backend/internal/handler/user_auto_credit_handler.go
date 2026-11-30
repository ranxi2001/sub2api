package handler

import (
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// Customer projections deliberately exclude trigger identities, internal notes,
// administrator IDs and credit configuration/limits.
type userAutoCreditEntry struct {
	ID        int64      `json:"id"`
	Amount    string     `json:"amount"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	SettledAt *time.Time `json:"settled_at"`
}
type userAutoCreditResponse struct {
	Enabled      bool                  `json:"enabled"`
	Outstanding  string                `json:"outstanding"`
	Entries      []userAutoCreditEntry `json:"entries"`
	HasMore      bool                  `json:"has_more"`
	NextBeforeID int64                 `json:"next_before_id"`
}

// GetMyAutoCredit only reads the authenticated customer's own ledger.
// GET /api/v1/user/auto-credit?before_id=123
func (h *UserHandler) GetMyAutoCredit(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	before := int64(0)
	if raw, exists := c.GetQuery("before_id"); exists {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			response.BadRequest(c, "Invalid before_id")
			return
		}
		before = value
	}
	if h.autoCredit == nil {
		response.Error(c, 503, "Auto credit unavailable")
		return
	}
	state, err := h.autoCredit.GetPage(c.Request.Context(), subject.UserID, "all", before)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	out := userAutoCreditResponse{
		Enabled: state.Config.Enabled, Outstanding: state.Outstanding,
		Entries: make([]userAutoCreditEntry, 0, len(state.Entries)),
		HasMore: state.HasMore, NextBeforeID: state.NextBeforeID,
	}
	for _, e := range state.Entries {
		out.Entries = append(out.Entries, userAutoCreditEntry{
			ID: e.ID, Amount: e.Amount, Status: e.Status, CreatedAt: e.CreatedAt, SettledAt: e.SettledAt,
		})
	}
	response.Success(c, out)
}
