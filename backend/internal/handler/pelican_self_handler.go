package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *PelicanShowcaseHandler) BindGateway(r http.Handler, trustForwardedIP bool) {
	h.gateway = r
	h.trustForwardedIP = trustForwardedIP
}

func selfResult(c *gin.Context, data any, err error) {
	c.Header("Cache-Control", "no-store")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}
func (h *PelicanShowcaseHandler) SelfSettings(c *gin.Context) {
	cfg, err := h.showcase.SelfTests.Settings(c.Request.Context())
	selfResult(c, cfg, err)
}
func (h *PelicanShowcaseHandler) UpdateSelfSettings(c *gin.Context) {
	var cfg service.PelicanSelfSettings
	if c.ShouldBindJSON(&cfg) != nil {
		response.BadRequest(c, "Invalid settings")
		return
	}
	selfResult(c, cfg, h.showcase.SelfTests.Update(c.Request.Context(), cfg))
}

func (h *PelicanShowcaseHandler) SelfOptions(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "Login required")
		return
	}
	data, err := h.showcase.SelfTests.Options(c.Request.Context(), subject.UserID)
	selfResult(c, data, err)
}

func (h *PelicanShowcaseHandler) SelfQuote(c *gin.Context) { h.submitSelf(c, true) }
func (h *PelicanShowcaseHandler) StartSelf(c *gin.Context) { h.submitSelf(c, false) }
func (h *PelicanShowcaseHandler) submitSelf(c *gin.Context, quote bool) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "Login required")
		return
	}
	var input service.PelicanSelfInput
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "Invalid self test")
		return
	}
	if quote {
		data, err := h.showcase.SelfTests.Quote(c.Request.Context(), subject.UserID, input)
		selfResult(c, data, err)
		return
	}
	ids, err := h.showcase.SelfTests.Start(c.Request.Context(), subject.UserID, input, h.gateway, ip.GetSecurityClientIP(c, h.trustForwardedIP))
	selfResult(c, gin.H{"ids": ids}, err)
}

func (h *PelicanShowcaseHandler) SelfList(c *gin.Context) { h.selfWorks(c, service.PelicanSelfQuery{}) }
func (h *PelicanShowcaseHandler) SelfMine(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Login required")
		return
	}
	h.selfWorks(c, service.PelicanSelfQuery{UserID: subject.UserID})
}
func (h *PelicanShowcaseHandler) SelfAdmin(c *gin.Context) {
	h.selfWorks(c, service.PelicanSelfQuery{Admin: true})
}

func (h *PelicanShowcaseHandler) SelfVisibility(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Login required")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var input struct {
		Public *bool `json:"public"`
	}
	if err != nil || id < 1 || c.ShouldBindJSON(&input) != nil || input.Public == nil {
		response.BadRequest(c, "Invalid visibility setting")
		return
	}
	selfResult(c, input, h.showcase.SelfTests.SetVisibility(c.Request.Context(), subject.UserID, id, *input.Public))
}

func (h *PelicanShowcaseHandler) selfWorks(c *gin.Context, q service.PelicanSelfQuery) {
	if id := c.Param("id"); id != "" {
		q.ID, _ = strconv.ParseInt(id, 10, 64)
		if q.ID < 1 {
			response.BadRequest(c, "Invalid ID")
			return
		}
	}
	page, size := response.ParsePagination(c)
	if page > 1000000 {
		response.BadRequest(c, "Invalid page")
		return
	}
	size = min(48, size)
	q.Limit = size + 1
	q.Offset = (page - 1) * size
	if !q.Admin && q.ID == 0 && c.Query("grouped") == "true" {
		q.Grouped = true
		q.Limit = size
		if raw := c.Query("group_id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id < 1 {
				response.BadRequest(c, "Invalid group ID")
				return
			}
			q.GroupID = id
		}
	}
	q.Group = strings.TrimSpace(c.Query("group"))
	q.Model = strings.TrimSpace(c.Query("model"))
	q.Question = strings.TrimSpace(c.Query("question"))
	rows, err := h.showcase.SelfTests.List(c.Request.Context(), q)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if q.Grouped {
		selfResult(c, gin.H{"items": rows}, nil)
		return
	}
	if q.ID > 0 {
		if len(rows) == 0 {
			response.ErrorFrom(c, service.ErrPelicanShowcaseItemNotFound)
			return
		}
		selfResult(c, rows[0], nil)
		return
	}
	selfResult(c, gin.H{"items": rows[:min(size, len(rows))], "has_more": len(rows) > size}, nil)
}

func (h *PelicanShowcaseHandler) RemoveSelf(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if id < 1 {
		response.BadRequest(c, "Invalid ID")
		return
	}
	selfResult(c, gin.H{"removed": true}, h.showcase.SelfTests.Remove(c.Request.Context(), id))
}

func (h *PelicanShowcaseHandler) SelfQuestions(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Login required")
		return
	}
	var edit *service.PelicanPersonalBank
	if c.Request.Method == http.MethodPut {
		edit = &service.PelicanPersonalBank{}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
		if c.ShouldBindJSON(edit) != nil {
			response.BadRequest(c, "Invalid personal question bank")
			return
		}
	}
	bank, err := h.showcase.SelfTests.PersonalBank(c.Request.Context(), subject.UserID, edit)
	selfResult(c, bank, err)
}
