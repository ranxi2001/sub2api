package admin

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpsHandler) GetAIOpsFoundation(c *gin.Context) {
	if !allowAIOpsAdmin(c) {
		return
	}
	// Only this local evidence read accepts a caller-selected scope. Keep the
	// companion routes behind allowAIOps and reject ambiguous or unknown input.
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		response.BadRequest(c, "Invalid evidence query parameters")
		return
	}
	for key, values := range query {
		switch key {
		case "group_id", "model", "start_time", "end_time":
		default:
			response.BadRequest(c, "Unknown evidence query parameter")
			return
		}
		if len(values) != 1 || values[0] == "" {
			response.BadRequest(c, "Evidence query parameters require one non-empty value")
			return
		}
	}
	id, err := strconv.ParseInt(query.Get("group_id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid group")
		return
	}
	now := time.Now().UTC()
	end := now
	start := end.Add(-15 * time.Minute)
	if value := query.Get("end_time"); value != "" {
		end, err = time.Parse(time.RFC3339, value)
		if err != nil {
			response.BadRequest(c, "Invalid end time")
			return
		}
		start = end.Add(-15 * time.Minute)
	}
	if value := query.Get("start_time"); value != "" {
		start, err = time.Parse(time.RFC3339, value)
		if err != nil {
			response.BadRequest(c, "Invalid start time")
			return
		}
	}
	scope := service.AIOpsScope{GroupID: id, Model: query.Get("model"), Start: start, End: end}
	if !scope.Valid(now) {
		response.BadRequest(c, "A group, model and past window of at most one hour are required")
		return
	}
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Evidence unavailable")
		return
	}
	data, err := h.opsService.GetAIOpsFoundation(c.Request.Context(), scope)
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	response.Success(c, data)
}
