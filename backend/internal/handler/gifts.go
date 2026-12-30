package handler

import (
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
)

func (h *UserHandler) MyGifts(c *gin.Context) {
	a, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || a.UserID <= 0 {
		response.Unauthorized(c, "请登录")
		return
	}
	if service.SubsiteIDFromContext(c.Request.Context()) != nil {
		response.Success(c, gin.H{"rows": []service.GiftRow{}})
		return
	}
	h.showGifts(c, a.UserID)
}
func (h *UserHandler) showGifts(c *gin.Context, uid int64) {
	c.Header("Cache-Control", "no-store")
	data, err := h.userService.GiftPanel(c.Request.Context(), uid)
	if err != nil {
		response.InternalError(c, "暂时无法读取赠送记录")
		return
	}
	response.Success(c, data)
}
func (h *UserHandler) AdminGifts(c *gin.Context) {
	ctx := c.Request.Context()
	actor, ok := middleware.GetAuthSubjectFromContext(c)
	role, _ := middleware.GetUserRoleFromContext(c)
	_, observer := service.ObserverGroupIDs(ctx)
	if !ok || actor.UserID <= 0 || role != "admin" || c.GetString("auth_method") != "jwt" || observer || service.SubsiteIDFromContext(ctx) != nil || adminaccess.FromContext(ctx) != nil {
		response.Error(c, http.StatusForbidden, "仅主站完整管理员可操作")
		return
	}
	if c.Request.Method == http.MethodGet {
		h.showGifts(c, 0)
		return
	}
	var input service.GiftInput
	if c.ContentType() != "application/json" || c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "请核对申请内容")
		return
	}
	replay, err := h.userService.GrantGifts(ctx, actor.UserID, input)
	switch {
	case errors.Is(err, service.ErrBadGift):
		response.BadRequest(c, "请核对金额、收件范围、有效期和确认状态")
	case errors.Is(err, service.ErrGiftConflict):
		response.Error(c, 409, "批次或活动名重复、用户状态变化，或已有未结算的限时额度。请刷新核对。")
	case err != nil:
		response.InternalError(c, "提交结果未确认，请先刷新记录，避免重复发放。")
	default:
		response.Success(c, gin.H{"batch_id": input.Batch, "recipients": len(input.IDs), "replayed": replay})
	}
}
