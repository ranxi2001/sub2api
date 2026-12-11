package handler

import (
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SubsiteHandler) AdminList(c *gin.Context) {
	v, err := h.s.Repository().List(c.Request.Context(), 0, true)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *SubsiteHandler) AdminStatus(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid site ID")
		return
	}
	var q struct {
		Status string `json:"status"`
	}
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	if err = h.s.Repository().SetStatus(c.Request.Context(), id, q.Status); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"updated": true})
}
func (h *SubsiteHandler) AdminGroups(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid site ID")
		return
	}
	if c.Request.Method == "GET" {
		v, e := h.s.Repository().Groups(c.Request.Context(), id)
		if e != nil {
			response.ErrorFrom(c, e)
			return
		}
		response.Success(c, v)
		return
	}
	var q service.SubsiteGroup
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	if err = h.s.Repository().SetGroup(c.Request.Context(), id, 0, true, q); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"updated": true})
}
func (h *SubsiteHandler) Settings(c *gin.Context) {
	v, err := h.s.CollaborationSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *SubsiteHandler) SaveSettings(c *gin.Context) {
	var q service.CollaborationSettings
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	if err := h.s.SaveCollaborationSettings(c.Request.Context(), q); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, q)
}
func (h *SubsiteHandler) Ledger(c *gin.Context) {
	id, _, ok := h.site(c)
	if !ok {
		return
	}
	repo, ok := h.s.Repository().(service.SubsiteLedgerReader)
	if !ok {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	v, err := repo.Ledger(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *SubsiteHandler) AdminSettle(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid site ID")
		return
	}
	u, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var q struct {
		OperationID string    `json:"operation_id"`
		Start       time.Time `json:"start"`
		End         time.Time `json:"end"`
	}
	if c.ShouldBindJSON(&q) != nil || len(q.OperationID) < 8 || len(q.OperationID) > 128 || q.Start.IsZero() || !q.End.After(q.Start) || q.End.Sub(q.Start) > 366*24*time.Hour {
		response.BadRequest(c, "Invalid settlement period or operation ID")
		return
	}
	repo, ok := h.s.Repository().(service.SubsiteLedgerReader)
	if !ok {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	v, err := repo.Settle(c.Request.Context(), id, u.UserID, q.OperationID, q.Start, q.End)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
