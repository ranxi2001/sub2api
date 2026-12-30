package admin

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

func (h *PluginHandler) Preview(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, h.manager.MaxUploadBytes()+(1<<20))
	defer func() {
		if c.Request.MultipartForm != nil {
			_ = c.Request.MultipartForm.RemoveAll()
		}
	}()
	file, header, err := c.Request.FormFile("plugin")
	if err != nil {
		response.BadRequest(c, "请选择有效的 .s2plugin 文件")
		return
	}
	defer func() { _ = file.Close() }()
	if !strings.HasSuffix(strings.ToLower(header.Filename), ".s2plugin") {
		response.BadRequest(c, "插件包扩展名必须是 .s2plugin")
		return
	}
	preview, err := h.manager.Preview(c.Request.Context(), file)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, preview)
}
