package admin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetOpenAIWebSocketIngress(c *gin.Context) {
	mode, err := h.settingService.GetOpenAIWebSocketIngressMode(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"mode": mode, "enabled": mode != service.OpenAIWebSocketIngressModeDisabled})
}

func (h *SettingHandler) UpdateOpenAIWebSocketIngress(c *gin.Context) {
	var raw map[string]json.RawMessage
	decoder := json.NewDecoder(c.Request.Body)
	if err := decoder.Decode(&raw); err != nil {
		response.BadRequest(c, "Invalid OpenAI WebSocket ingress settings")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		response.BadRequest(c, "Invalid OpenAI WebSocket ingress settings")
		return
	}
	if len(raw) == 0 {
		response.BadRequest(c, "mode or enabled is required")
		return
	}
	for key := range raw {
		if key != "mode" && key != "enabled" {
			response.BadRequest(c, fmt.Sprintf("unknown field %q", key))
			return
		}
	}
	modeRaw, hasMode := raw["mode"]
	enabledRaw, hasEnabled := raw["enabled"]
	var mode string
	if hasMode {
		if err := json.Unmarshal(modeRaw, &mode); err != nil {
			response.BadRequest(c, "mode must be a string")
			return
		}
		mode = strings.ToLower(strings.TrimSpace(mode))
		if mode != service.OpenAIWebSocketIngressModeAuto && mode != service.OpenAIWebSocketIngressModeEnabled && mode != service.OpenAIWebSocketIngressModeDisabled {
			response.BadRequest(c, "mode must be auto, enabled, or disabled")
			return
		}
	}
	if hasEnabled {
		if token := bytes.TrimSpace(enabledRaw); !bytes.Equal(token, []byte("true")) && !bytes.Equal(token, []byte("false")) {
			response.BadRequest(c, "enabled must be a boolean")
			return
		}
		var enabled bool
		if err := json.Unmarshal(enabledRaw, &enabled); err != nil {
			response.BadRequest(c, "enabled must be a boolean")
			return
		}
		legacyMode := service.OpenAIWebSocketIngressModeDisabled
		if enabled {
			legacyMode = service.OpenAIWebSocketIngressModeEnabled
		}
		if hasMode && mode != legacyMode {
			response.BadRequest(c, "mode and enabled are contradictory")
			return
		}
		mode = legacyMode
	}
	if err := h.settingService.SetOpenAIWebSocketIngressMode(c.Request.Context(), mode); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	slog.Info("openai websocket ingress settings updated", "audit", true, "mode", mode, "enabled", mode != service.OpenAIWebSocketIngressModeDisabled)
	response.Success(c, gin.H{"mode": mode, "enabled": mode != service.OpenAIWebSocketIngressModeDisabled})
}
