package admin

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AccountHandler) antiDistillationAccountID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "账号 ID 无效")
		return 0, false
	}
	if h.antiDistillation == nil {
		response.Error(c, http.StatusServiceUnavailable, "账号保护服务暂时不可用")
		return 0, false
	}
	return id, true
}

func (h *AccountHandler) GetAntiDistillation(c *gin.Context) {
	id, ok := h.antiDistillationAccountID(c)
	if !ok {
		return
	}
	cfg, err := h.antiDistillation.GetConfig(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, cfg)
}

func (h *AccountHandler) SaveAntiDistillation(c *gin.Context) {
	id, ok := h.antiDistillationAccountID(c)
	if !ok {
		return
	}
	var input struct {
		Enabled      *bool `json:"enabled"`
		PauseMinutes *int  `json:"pause_minutes"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Enabled == nil || input.PauseMinutes == nil {
		response.BadRequest(c, "请提供 enabled 和 pause_minutes")
		return
	}
	cfg := service.AccountAntiDistillationConfig{Enabled: *input.Enabled, PauseMinutes: *input.PauseMinutes}
	if err := h.antiDistillation.SaveConfig(c.Request.Context(), id, cfg); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, cfg)
}
