package handler

import (
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/qqbot"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func (h *QQBotHandler) ManualModeration(c *gin.Context) {
	if !requireQQBotAdmin(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var req qqbot.ManualModerationRequest
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "手动处置请求格式不正确")
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Forbidden(c, "缺少管理员身份")
		return
	}
	req.ActorID = subject.UserID
	result, err := h.bot.ManualModeration(c.Request.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, qqbot.ErrManualModerationInvalid), errors.Is(err, qqbot.ErrManualModerationScope):
			response.BadRequest(c, err.Error())
		case errors.Is(err, qqbot.ErrManualModerationAlreadyActioned):
			response.Success(c, result)
		default:
			response.Error(c, http.StatusBadGateway, err.Error())
		}
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, result)
}
