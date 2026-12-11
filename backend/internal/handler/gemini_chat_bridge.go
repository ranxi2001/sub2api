package handler

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// GeminiInboundUsesNativeUpstream 报告这次 /v1beta/models 请求是否仍走 Gemini
// 或 Antigravity 原生上游。其他平台改走 Chat Completions 桥，由账号自己的协议
// 分流决定上游端点。
func GeminiInboundUsesNativeUpstream(c *gin.Context) bool {
	if middleware.HasForcePlatform(c) {
		return true
	}
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.Group == nil {
		return true
	}
	switch platform := effectiveAPIKeyPlatform(c, apiKey); platform {
	case "", service.PlatformGemini, service.PlatformAntigravity, service.PlatformComposite:
		return true
	default:
		return !service.PlatformAcceptsGeminiInboundBridge(platform)
	}
}

// SelectGeminiChatCompletionsHandler 按分组平台选择已经存在的 Chat Completions
// 入口。OpenAI 网关族会再按账号协议转到 /v1/chat/completions、/v1/responses 或
// /v1/messages；Anthropic 分组转到 /v1/messages。
func SelectGeminiChatCompletionsHandler(platform string, openAI *OpenAIGatewayHandler, gateway *GatewayHandler) gin.HandlerFunc {
	if !service.PlatformAcceptsGeminiInboundBridge(platform) {
		return nil
	}
	if domain.UsesOpenAIGateway(platform) {
		if openAI == nil {
			return nil
		}
		return openAI.ChatCompletions
	}
	if gateway == nil {
		return nil
	}
	return gateway.ChatCompletions
}

// ServeGeminiViaChatCompletions 把 /v1beta/models/{model}:{action} 转成 Chat
// Completions 请求，复用对应网关的调度、计费和上游协议分流，再把响应写回 Gemini 格式。
func ServeGeminiViaChatCompletions(c *gin.Context, chat gin.HandlerFunc) {
	if c == nil {
		return
	}
	if chat == nil {
		googleError(c, http.StatusBadRequest, "API key group platform is not supported for /v1beta/models")
		return
	}
	modelName, action, err := parseGeminiModelAction(strings.TrimPrefix(c.Param("modelAction"), "/"))
	if err != nil {
		googleError(c, http.StatusNotFound, err.Error())
		return
	}
	if !acceptableBridgedModelName(modelName) {
		googleError(c, http.StatusBadRequest, "Invalid model in URL")
		return
	}
	// 复合分组把公开模型解析成上游模型后只写在上下文里。Chat Completions 的 model
	// 必须用这个上游模型，URL 里的名字只作为没解析到时的回落。
	if resolvedModel, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok {
		if resolved := strings.TrimSpace(resolvedModel); acceptableBridgedModelName(resolved) {
			modelName = resolved
		}
	}
	switch action {
	case gemini.ActionGenerateContent, gemini.ActionStreamGenerateContent, gemini.ActionCountTokens:
	default:
		googleError(c, http.StatusNotFound, "Unsupported action: "+action)
		return
	}
	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if middleware.RejectRequestBodyReadError(c, err) {
			return
		}
		if maxErr, ok := extractMaxBytesError(err); ok {
			googleError(c, http.StatusRequestEntityTooLarge, buildBodyTooLargeMessage(maxErr.Limit))
			return
		}
		googleError(c, http.StatusBadRequest, "Failed to read request body")
		return
	}
	if len(body) == 0 {
		googleError(c, http.StatusBadRequest, "Request body is empty")
		return
	}
	if action == gemini.ActionCountTokens {
		if !gjson.ValidBytes(body) {
			googleError(c, http.StatusBadRequest, "Failed to parse request body")
			return
		}
		tokens, characters := apicompat.EstimateGeminiTotalTokens(body)
		c.JSON(http.StatusOK, gin.H{"totalTokens": tokens, "totalBillableCharacters": characters})
		return
	}

	stream := action == gemini.ActionStreamGenerateContent
	chatBody, err := apicompat.GeminiGenerateContentToChatCompletions(modelName, body, stream)
	if err != nil {
		googleError(c, http.StatusBadRequest, err.Error())
		return
	}
	requestmodel.ResetRequestBody(c.Request, chatBody)
	writer := service.NewGeminiChatResponseWriter(c.Writer, modelName)
	c.Writer = writer
	defer writer.Finish()
	chat(c)
}

func (h *GatewayHandler) writeBridgedGeminiModelList(c *gin.Context, apiKey *service.APIKey) {
	ids := h.bridgedGeminiModelIDs(c, apiKey)
	models := make([]gemini.Model, 0, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		models = append(models, gemini.FallbackModel(id))
	}
	c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: models})
}

func (h *GatewayHandler) writeBridgedGeminiModel(c *gin.Context, modelName string) {
	if !acceptableBridgedModelName(modelName) {
		googleError(c, http.StatusBadRequest, "Invalid model in URL")
		return
	}
	c.JSON(http.StatusOK, gemini.FallbackModel(modelName))
}

func (h *GatewayHandler) bridgedGeminiModelIDs(c *gin.Context, apiKey *service.APIKey) []string {
	platform := effectiveAPIKeyPlatform(c, apiKey)
	var ids []string
	if h != nil && h.gatewayService != nil && apiKey != nil {
		ids = h.gatewayService.GeminiBridgeModelIDs(c.Request.Context(), apiKey.GroupID, platform)
	}
	if ids == nil {
		ids = service.DefaultModelIDsForPlatform(platform)
	}
	if apiKey != nil && apiKey.Group != nil && apiKey.Group.ModelAllowlistEnabled() {
		ids = apiKey.Group.ModelAllowlist.FilterForListing(ids)
	}
	if apiKey != nil {
		ids = service.FilterUserGroupDeniedModelIDs(ids, apiKey.DeniedModelsInGroup())
	}
	return ids
}

func acceptableBridgedModelName(model string) bool {
	model = strings.TrimSpace(model)
	if model == "" || len(model) > 256 || strings.Contains(model, "..") {
		return false
	}
	return !strings.ContainsAny(model, " \t\r\n?#\\")
}
