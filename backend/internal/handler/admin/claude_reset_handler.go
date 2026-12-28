package admin

import (
	"context"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type claudeResetReader interface {
	Query(context.Context, int64) (*service.ClaudeResetCredits, error)
}

type ClaudeResetOutcome struct {
	Outcome       string                      `json:"outcome"`
	Reason        string                      `json:"reason,omitempty"`
	Cleared       []string                    `json:"cleared,omitempty"`
	CooldownUntil *time.Time                  `json:"cooldown_until,omitempty"`
	Credits       *service.ClaudeResetCredits `json:"credits,omitempty"`
	Replayed      bool                        `json:"replayed"`
}

type claudeResetRedeemer interface {
	Redeem(context.Context, int64, string) (*ClaudeResetOutcome, error)
}

func (h *AccountHandler) SetClaudeResetCreditService(s claudeResetReader) {
	h.claudeResetCredits = s
}

func (h *AccountHandler) ClaudeResetCredits(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	if h.claudeResetCredits == nil {
		response.Error(c, 503, "Claude reset service unavailable")
		return
	}
	status, err := h.claudeResetCredits.Query(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, status)
}

// RedeemClaudeResetCredit consumes the upstream next reset credit. The request has
// no body: the server picks the grant; the Idempotency-Key header identifies one
// operator confirmation and replays its outcome.
func (h *AccountHandler) RedeemClaudeResetCredit(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	redeemer, ok := h.claudeResetCredits.(claudeResetRedeemer)
	if !ok {
		response.Error(c, 503, "Claude reset service unavailable")
		return
	}
	result, err := redeemer.Redeem(c.Request.Context(), id, c.GetHeader("Idempotency-Key"))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}
