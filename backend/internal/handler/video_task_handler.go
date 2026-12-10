package handler

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type VideoTaskHandler struct {
	repo   service.VideoTaskRepository
	reader videoTaskReader
}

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
	if c.Query("refresh") == "1" && h.reader != nil {
		candidates := append([]service.VideoTask(nil), items...)
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].RefreshedAt == nil {
				return candidates[j].RefreshedAt != nil
			}
			return candidates[j].RefreshedAt != nil && candidates[i].RefreshedAt.Before(*candidates[j].RefreshedAt)
		})
		var wg sync.WaitGroup
		count := 0
		for i := range candidates {
			if service.VideoTaskTerminal(candidates[i].Status) {
				continue
			}
			if count == 4 {
				break
			}
			count++
			task := candidates[i]
			child := c.Copy()
			wg.Add(1)
			go func() { defer wg.Done(); h.refresh(child, &task) }()
		}
		wg.Wait()
		readCtx, readCancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer readCancel()
		items, total, err = h.repo.List(readCtx, f)
		if err != nil {
			response.Error(c, http.StatusServiceUnavailable, "Video task history unavailable; retry reading later")
			return
		}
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
	if c.Query("refresh") == "1" && h.reader != nil {
		h.refresh(c, task)
		readCtx, readCancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer readCancel()
		task, err = h.repo.Get(readCtx, subject.UserID, id)
		if err != nil || task == nil {
			response.Error(c, http.StatusServiceUnavailable, "Video task history unavailable; retry reading later")
			return
		}
	}
	response.Success(c, task)
}

func (h *VideoTaskHandler) refresh(c *gin.Context, task *service.VideoTask) {
	child, cancel := videoTaskReadContext(c, 8*time.Second)
	defer cancel()
	claimed, err := h.repo.BeginRefresh(child.Request.Context(), task.UserID, task.ID)
	if err != nil || !claimed {
		return
	}
	receipt, err := h.reader.Receipt(child, task)
	code := ""
	if err != nil {
		code = "read_unavailable"
		receipt = nil
	}
	// Keep a timeout observation after the upstream's 8s deadline, while still
	// cancelling the metadata write when the browser hides/closes the request.
	writeCtx, writeCancel := context.WithTimeout(c.Request.Context(), time.Second)
	defer writeCancel()
	_ = h.repo.SaveReceipt(writeCtx, task.UserID, task.ID, receipt, code)
}

func (h *VideoTaskHandler) Keys(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	items, err := h.repo.KeyOptions(ctx, subject.UserID)
	if err != nil {
		response.Error(c, 503, "Video task filters unavailable")
		return
	}
	response.Success(c, items)
}

func (h *VideoTaskHandler) Content(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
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
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	task, err := h.repo.Get(ctx, subject.UserID, id)
	if err != nil {
		response.Error(c, 503, "Video task read unavailable")
		return
	}
	if task == nil {
		response.NotFound(c, "Video task not found")
		return
	}
	// Browser playback uses an authenticated full fetch and a local blob URL.
	// Reject all Range requests instead of forwarding unbounded/multipart ranges.
	if c.GetHeader("Range") != "" {
		response.Error(c, 416, "Range requests are not supported; fetch the complete video")
		return
	}
	if h.reader == nil {
		response.Error(c, 503, "Video media unavailable; retry reading later")
		return
	}
	child, readCancel := videoTaskReadContext(c, 50*time.Second)
	defer readCancel()
	body, kind, err := h.reader.Media(child, task, c.Param("output"))
	if err != nil {
		response.Error(c, 502, "Video media is not ready, has expired, or could not be read; retry reading later")
		return
	}
	c.Header("Content-Disposition", `inline; filename="video-`+id+`.mp4"`)
	c.Data(http.StatusOK, kind, body)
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
