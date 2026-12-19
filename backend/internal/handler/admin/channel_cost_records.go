package admin

import (
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ChannelHandler) channelCostRepo(c *gin.Context) (service.ChannelCostRepository, bool) {
	repo, ok := h.upstreamChannelRepo(c)
	if !ok {
		return nil, false
	}
	r, ok := repo.(service.ChannelCostRepository)
	if !ok {
		response.Error(c, 503, "渠道成本记录暂不可用")
	}
	return r, ok
}

func channelCostError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrChannelCostValidation) || errors.Is(err, service.ErrChannelCostConflict) {
		response.ErrorFrom(c, err)
	} else {
		response.InternalError(c, "渠道成本记录操作失败，请重试")
	}
}

func (h *ChannelHandler) ListChannelCostOptions(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	r, ok := h.channelCostRepo(c)
	if !ok {
		return
	}
	out, err := r.ListChannelCostOptions(c.Request.Context())
	if err != nil {
		channelCostError(c, err)
		return
	}
	response.Success(c, gin.H{"items": out})
}

func (h *ChannelHandler) ListChannelCostRecords(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	r, ok := h.channelCostRepo(c)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	out, err := r.ListChannelCostRecords(c.Request.Context(), page, size)
	if err != nil {
		channelCostError(c, err)
		return
	}
	response.Success(c, out)
}

func (h *ChannelHandler) CreateChannelCostRecord(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var draft service.ChannelCostDraft
	if c.ShouldBindJSON(&draft) != nil || service.NormalizeChannelCostDraft(&draft) != nil {
		channelCostError(c, service.ErrChannelCostValidation)
		return
	}
	r, ok := h.channelCostRepo(c)
	if !ok {
		return
	}
	actor := int64(0)
	if subject, ok := middleware.GetAuthSubjectFromContext(c); ok {
		actor = subject.UserID
	}
	middleware.SetAuditAction(c, "admin.channel_cost.create")
	out, err := r.CreateChannelCostRecord(c.Request.Context(), draft, actor)
	if err != nil {
		channelCostError(c, err)
		return
	}
	response.Success(c, out)
}
