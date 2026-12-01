package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
	"time"
)

func (h *OpsHandler) GetAIOpsFoundation(c *gin.Context) {
	if !allowAIOps(c) {
		return
	}
	id, err := strconv.ParseInt(c.Query("group_id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid group")
		return
	}
	end := time.Now().UTC()
	start := end.Add(-15 * time.Minute)
	if value := c.Query("end_time"); value != "" {
		end, err = time.Parse(time.RFC3339, value)
		if err != nil {
			response.BadRequest(c, "Invalid end time")
			return
		}
		start = end.Add(-15 * time.Minute)
	}
	if value := c.Query("start_time"); value != "" {
		start, err = time.Parse(time.RFC3339, value)
		if err != nil {
			response.BadRequest(c, "Invalid start time")
			return
		}
	}
	scope := service.AIOpsScope{GroupID: id, Model: c.Query("model"), Start: start, End: end}
	if !scope.Valid(time.Now()) {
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
