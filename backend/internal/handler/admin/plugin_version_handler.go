package admin

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func (h *PluginHandler) ListVersions(c *gin.Context) {
	id, ok := pluginIDParam(c)
	if !ok {
		return
	}
	versions, err := h.manager.ListVersions(c.Request.Context(), id)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, versions)
}

func (h *PluginHandler) RollbackVersion(c *gin.Context) {
	id, ok := pluginIDParam(c)
	if !ok {
		return
	}
	versionID, err := strconv.ParseInt(c.Param("version_id"), 10, 64)
	if err != nil || versionID <= 0 {
		response.BadRequest(c, "插件版本 ID 无效")
		return
	}
	var installedBy *int64
	if subject, ok := middleware.GetAuthSubjectFromContext(c); ok && subject.UserID > 0 {
		installedBy = &subject.UserID
	}
	plugin, err := h.manager.Rollback(c.Request.Context(), id, versionID, installedBy)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, plugin)
}
