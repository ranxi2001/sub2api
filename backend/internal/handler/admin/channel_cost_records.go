package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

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
	if errors.Is(err, service.ErrChannelCostValidation) || errors.Is(err, service.ErrChannelCostConflict) || errors.Is(err, service.ErrUpstreamChannelNotFound) {
		response.ErrorFrom(c, err)
	} else {
		response.InternalError(c, "渠道成本记录操作失败，请重试")
	}
}

func (h *ChannelHandler) ListChannelCostRecords(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	r, ok := h.channelCostRepo(c)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	out, err := r.ListChannelCostRecords(c.Request.Context(), service.ChannelCostFilter{ChannelID: c.Query("channel_id"), PaymentMethod: c.Query("payment_method"), Page: page, PageSize: size})
	if err != nil {
		channelCostError(c, err)
		return
	}
	response.Success(c, out)
}

func (h *ChannelHandler) CreateChannelCostRecord(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var draft service.ChannelCostDraft
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	draft.ChannelID = c.Param("id")
	if decoder.Decode(&draft) != nil || decoder.Decode(new(any)) != io.EOF || service.NormalizeChannelCostDraft(&draft) != nil {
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

func (h *ChannelHandler) ListChannelRechargeTargets(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	r, ok := h.channelCostRepo(c)
	if !ok {
		return
	}
	items, err := r.ListChannelRechargeTargets(c.Request.Context())
	if err != nil {
		channelCostError(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}
