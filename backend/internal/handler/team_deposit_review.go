package handler

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Team membership (including ownership) is not authority to clear personal
// billing holds. Restrict both the evidence and the decision to a site admin.
func (h *TeamHandler) transferReviewSubjects(c *gin.Context) (actor, userID int64, ok bool) {
	c.Header("Cache-Control", "private, no-store")
	role, _ := middleware.GetUserRoleFromContext(c)
	if role != service.RoleAdmin || c.GetString("auth_method") != service.AuditAuthMethodJWT {
		response.ErrorFrom(c, service.ErrTeamForbidden)
		return 0, 0, false
	}
	actor, ok = h.requireInteractiveUser(c)
	if !ok {
		return 0, 0, false
	}
	userID, ok = parseTeamPathID(c, "id")
	return actor, userID, ok
}

func (h *TeamHandler) PersonalTransferReview(c *gin.Context) {
	actor, userID, ok := h.transferReviewSubjects(c)
	if !ok {
		return
	}
	preview, err := h.teamService.PersonalTransferReview(c.Request.Context(), actor, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, preview)
}

func (h *TeamHandler) ChangePersonalTransferReview(c *gin.Context) {
	actor, userID, ok := h.transferReviewSubjects(c)
	if !ok {
		return
	}
	var body struct {
		service.PersonalTransferReviewChange
		Verification *teamVerificationRequest `json:"verification"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, teamSensitiveBodyMaxBytes))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || !body.Valid() || body.Verification == nil || body.Verification.Password == "" {
		response.ErrorFrom(c, service.ErrTeamInvalidInput)
		return
	}
	if h.users == nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if !h.requireSensitiveVerification(c, actor, body.Verification, "") {
		return
	}
	middleware.SetAuditAction(c, "admin.users.team_deposit_review."+body.Action)
	middleware.SetAuditExtra(c, map[string]any{"target_user_id": userID, "requested_count": len(body.IDs)})
	decision, err := h.teamService.ChangePersonalTransferReview(c.Request.Context(), actor, userID, body.PersonalTransferReviewChange)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"event_id": decision.BatchID, "matched_count": decision.Count})
	response.Success(c, decision)
}
