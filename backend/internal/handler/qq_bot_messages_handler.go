package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/qqbot"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"
)

func (h *QQBotHandler) ListGroupMessages(c *gin.Context) {
	if !requireQQBotAdmin(c) {
		return
	}
	f := qqbot.ArchiveFilter{Group: c.Query("group_openid"), Member: c.Query("member_openid"), Keyword: c.Query("keyword")}
	page, e1 := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, e2 := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if e1 != nil || e2 != nil || page < 1 || page > 1000000 || size < 1 || size > 100 || len(f.Group) > 128 || len(f.Member) > 128 || utf8.RuneCountInString(f.Keyword) > 4000 {
		response.BadRequest(c, "归档查询参数无效")
		return
	}
	f.Page, f.Size = page, size
	for key, dst := range map[string]**time.Time{"since": &f.Since, "until": &f.Until} {
		if raw, ok := c.GetQuery(key); ok {
			v, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				response.BadRequest(c, "请使用 RFC3339 时间")
				return
			}
			*dst = &v
		}
	}
	if f.Since != nil && f.Until != nil && !f.Since.Before(*f.Until) {
		response.BadRequest(c, "结束时间应晚于开始时间")
		return
	}
	out, err := h.bot.ListGroupMessages(c.Request.Context(), f)
	if err != nil {
		response.InternalError(c, "读取群消息失败")
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, out)
}

func (h *QQBotHandler) ArchiveImage(c *gin.Context) {
	if !requireQQBotAdmin(c) {
		return
	}
	group, message, ref := c.Query("group_openid"), c.Query("message_id"), c.Query("stored_ref")
	if group == "" || len(group) > 128 || message == "" || len(message) > 1024 || ref == "" || len(ref) > 256 {
		response.BadRequest(c, "图片引用无效")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	data, err := h.bot.ArchiveImage(c.Request.Context(), group, message, ref)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Data(http.StatusOK, http.DetectContentType(data), data)
}
