package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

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
