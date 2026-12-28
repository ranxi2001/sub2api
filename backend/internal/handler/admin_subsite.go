package handler

import (
	"encoding/json"
	"io"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type AdminSubsiteHandler struct{ s *service.SubsiteService }

func NewAdminSubsiteHandler(s *service.SubsiteService) *AdminSubsiteHandler {
	return &AdminSubsiteHandler{s: s}
}

func (h *AdminSubsiteHandler) List(c *gin.Context) {
	v, err := h.s.Repository().List(c.Request.Context(), 0, true)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}

func (h *AdminSubsiteHandler) OpsOverview(c *gin.Context) {
	reader, ok := h.s.Repository().(service.SubsiteAdminOpsReader)
	if !ok {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	result, err := reader.AdminOpsOverview(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *AdminSubsiteHandler) PendingCount(c *gin.Context) {
	reader, ok := h.s.Repository().(service.SubsiteAdminOpsReader)
	if !ok {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	count, err := reader.PendingCount(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"count": count})
}

func (h *AdminSubsiteHandler) OpsGroups(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid site ID")
		return
	}
	reader, ok := h.s.Repository().(service.SubsiteAdminOpsReader)
	if !ok {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	result, err := reader.AdminOpsGroups(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}
func (h *AdminSubsiteHandler) Status(c *gin.Context) {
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
func (h *AdminSubsiteHandler) Groups(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid site ID")
		return
	}
	groups, err := h.s.Repository().AdminGroups(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, groups)
}

func (h *AdminSubsiteHandler) AuthorizeGroups(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid site ID")
		return
	}
	var request struct {
		All      bool    `json:"all"`
		GroupIDs []int64 `json:"group_ids"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
		response.BadRequest(c, "Expected all or group_ids")
		return
	}
	added, err := h.s.AuthorizeGroups(c.Request.Context(), id, request.All, request.GroupIDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"updated": true, "added": added})
}

func (h *AdminSubsiteHandler) Settings(c *gin.Context) {
	v, err := h.s.SubsiteSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *AdminSubsiteHandler) SaveSettings(c *gin.Context) {
	var q service.SubsiteSettings
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	if err := h.s.SaveSubsiteSettings(c.Request.Context(), q); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, q)
}
func (h *AdminSubsiteHandler) Settle(c *gin.Context) {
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
