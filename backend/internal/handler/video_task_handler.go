package handler

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type VideoTaskHandler struct{ repo service.VideoTaskRepository }

func NewVideoTaskHandler(repo service.VideoTaskRepository) *VideoTaskHandler {
	return &VideoTaskHandler{repo: repo}
}

func (h *VideoTaskHandler) List(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	f, ok := parseVideoTaskFilter(c, subject.UserID)
	if !ok {
		response.BadRequest(c, "Invalid video task filters; dates require RFC3339 offsets")
		return
	}
	if h == nil || h.repo == nil {
		response.Error(c, http.StatusServiceUnavailable, "Video task history unavailable; retry reading later")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	items, total, err := h.repo.List(ctx, f)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Video task history unavailable; retry reading later")
		return
	}
	response.Success(c, response.PaginatedData{Items: items, Total: total, Page: f.Page, PageSize: f.PageSize,
		Pages: int((total + int64(f.PageSize) - 1) / int64(f.PageSize))})
}

func (h *VideoTaskHandler) Get(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	id := c.Param("id")
	if parsed, err := uuid.Parse(id); err != nil || parsed.String() != id {
		response.NotFound(c, "Video task not found")
		return
	}
	if h == nil || h.repo == nil {
		response.Error(c, http.StatusServiceUnavailable, "Video task history unavailable; retry reading later")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	task, err := h.repo.Get(ctx, subject.UserID, id)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Video task history unavailable; retry reading later")
		return
	}
	if task == nil {
		response.NotFound(c, "Video task not found")
		return
	}
	response.Success(c, task)
}

func parseVideoTaskFilter(c *gin.Context, owner int64) (service.VideoTaskFilter, bool) {
	f := service.VideoTaskFilter{UserID: owner, TaskID: strings.TrimSpace(c.Query("task_id")),
		Model: strings.TrimSpace(c.Query("model")), Status: c.Query("status"), Page: 1, PageSize: 20}
	if len(f.TaskID) > 512 || len(f.Model) > 255 {
		return f, false
	}
	switch f.Status {
	case "", "submitted", "queued", "in_progress", "completed", "failed", "cancelled", "unknown":
	default:
		return f, false
	}
	for name, target := range map[string]*int{"page": &f.Page, "page_size": &f.PageSize} {
		if raw, exists := c.GetQuery(name); exists {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 1 || (name == "page" && value > 10000) || (name == "page_size" && value > 100) {
				return f, false
			}
			*target = value
		}
	}
	if raw, exists := c.GetQuery("api_key_id"); exists {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			return f, false
		}
		f.APIKeyID = value
	}
	for name, target := range map[string]**time.Time{"created_after": &f.CreatedAfter, "created_before": &f.CreatedBefore} {
		if raw, exists := c.GetQuery(name); exists {
			value, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				return f, false
			}
			value = value.UTC()
			*target = &value
		}
	}
	return f, f.CreatedAfter == nil || f.CreatedBefore == nil || f.CreatedAfter.Before(*f.CreatedBefore)
}
