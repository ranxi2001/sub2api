package admin

import (
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
)

func (h *AccountHandler) WeeklyPriority(c *gin.Context) {
	ctx := c.Request.Context()
	actor, has := middleware.GetAuthSubjectFromContext(c)
	role, ok := middleware.GetUserRoleFromContext(c)
	_, obs := service.ObserverGroupIDs(ctx)
	_, site := service.SubsiteTenantFromContext(ctx)
	if !has || !ok || role != "admin" || actor.UserID <= 0 || obs || site || adminaccess.FromContext(ctx) != nil || c.GetString("auth_method") != "jwt" {
		response.Error(c, 403, "仅主站完整管理员可操作")
		return
	}
	c.Header("Cache-Control", "no-store")
	var cfg *service.WeeklyConfig
	if c.Request.Method == http.MethodPut {
		cfg = new(service.WeeklyConfig)
		if c.ShouldBindJSON(cfg) != nil {
			response.BadRequest(c, "参数错误")
			return
		}
	}
	r, ok := h.adminService.(service.WeeklyStore)
	if !ok {
		response.InternalError(c, "服务不可用")
		return
	}
	p, err := r.WeeklyPriority(ctx, cfg, actor.UserID)
	if errors.Is(err, service.ErrWeekly) {
		response.BadRequest(c, "账号或阈值无效，或配置已更新，请刷新")
		return
	}
	if err != nil {
		response.InternalError(c, "操作未确认，请刷新")
		return
	}
	response.Success(c, p)
}
