package handler

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GET /api/v1/model-plaza/performance?group_id=...&platform=...&model=...
// The optional model selector is an exact pair. Never broaden malformed input
// into a whole-group query.
func (h *ModelPlazaHandler) Performance(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	unavailable := func() { response.NotFound(c, "Model plaza performance is unavailable") }
	if h.settingService == nil || h.performance == nil {
		unavailable()
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	rt := h.settingService.GetModelPlazaRuntime(ctx)
	subject, authed := middleware.GetAuthSubjectFromContext(c)
	if !rt.Enabled || rt.Mode != service.ModelPlazaModeV2 || !rt.PerformanceEnabled || (rt.RequireAuth && !authed) || (authed && subject.UserID <= 0) {
		unavailable()
		return
	}
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	groupID, parseErr := strconv.ParseInt(q.Get("group_id"), 10, 64)
	if err != nil || parseErr != nil || groupID <= 0 || len(q["group_id"]) != 1 {
		response.BadRequest(c, "A positive group_id is required")
		return
	}
	var selected *service.PlazaPerformanceModel
	if q.Has("platform") || q.Has("model") {
		p, m := q.Get("platform"), q.Get("model")
		if len(q["platform"]) != 1 || len(q["model"]) != 1 || strings.TrimSpace(p) == "" || strings.TrimSpace(m) == "" {
			response.BadRequest(c, "platform and model must be supplied together")
			return
		}
		selected = &service.PlazaPerformanceModel{Platform: p, Model: m}
	}
	result, err := h.performance.Get(ctx, rt, subject.UserID, groupID, selected)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Model plaza performance is temporarily unavailable")
		return
	}
	if result == nil {
		unavailable()
		return
	}
	response.Success(c, result)
}
