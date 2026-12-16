package handler

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *TeamHandler) teamActor(c *gin.Context) (int64, int64, bool) {
	c.Header("Cache-Control", "private, no-store")
	actor, ok := h.requireInteractiveUser(c)
	if !ok {
		return 0, 0, false
	}
	id, ok := parseTeamPathID(c, "id")
	return id, actor, ok
}

func (h *TeamHandler) ListAccess(c *gin.Context) {
	team, actor, ok := h.teamActor(c)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	res, err := h.teamService.ListAccess(c.Request.Context(), team, actor, pagination.PaginationParams{Page: page, PageSize: size})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, res)
}

func (h *TeamHandler) CreateAccess(c *gin.Context) {
	team, actor, ok := h.teamActor(c)
	if !ok {
		return
	}
	var req service.TeamAccessInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, teamSensitiveBodyMaxBytes)
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "invalid request")
		return
	}
	id, err := h.teamService.CreateAccess(c.Request.Context(), team, actor, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Created(c, gin.H{"id": id})
}

func (h *TeamHandler) DecideAccess(c *gin.Context) {
	team, actor, ok := h.teamActor(c)
	if !ok {
		return
	}
	id, ok := parseTeamPathID(c, "request_id")
	if !ok {
		return
	}
	var req struct {
		Action string `json:"action"`
		Note   string `json:"note"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, teamSensitiveBodyMaxBytes)
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "invalid decision")
		return
	}
	if err := h.teamService.DecideAccess(c.Request.Context(), team, actor, id, req.Action, req.Note); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (h *TeamHandler) ClaimKey(c *gin.Context) {
	team, actor, ok := h.teamActor(c)
	if !ok {
		return
	}
	id, ok := parseTeamPathID(c, "request_id")
	if !ok {
		return
	}
	var req struct {
		Verification *teamVerificationRequest `json:"verification"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, teamSensitiveBodyMaxBytes)
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "invalid verification")
		return
	}
	if !h.requireSensitiveVerification(c, actor, req.Verification, "") {
		return
	}
	key, err := h.keys.ClaimTeamKey(c.Request.Context(), team, actor, id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Created(c, teamKeyResponse(key, c.GetHeader("Accept-Language"), true))
}

func (h *TeamHandler) ListActivity(c *gin.Context) {
	team, actor, ok := h.teamActor(c)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	items, total, err := h.teamService.ListActivity(c.Request.Context(), team, actor, pagination.PaginationParams{Page: page, PageSize: size})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, total, page, size)
}

func (h *TeamHandler) Attention(c *gin.Context) {
	team, actor, ok := h.teamActor(c)
	if !ok {
		return
	}
	res, err := h.teamService.Attention(c.Request.Context(), team, actor)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, res)
}
