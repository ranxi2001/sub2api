package middleware

import (
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requesttiming"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// GroupModelAllowlist 是分组级模型白名单准入中间件，同时执行用户在分组内的禁用模型。
//
// 挂载位置：每条网关链的 apiKeyAuth 之后、compositeTarget 之前——
// 保证校验发生在合成路由改写与调度之前，且只看客户端书写的公开模型名。
//
// 行为：
//   - 快速路径：分组白名单未开启、且该 Key 所属用户在分组内没有禁用模型时直接放行，不读请求体。
//   - Responses WebSocket 入口跳过（首帧与后续 turn 由 ResponsesWebSocket 逐帧
//     校验）；Grok Realtime 的升级请求模型固定在查询参数里，仍走中间件校验，
//     其他路由伪造 Upgrade 头不得绕过校验。
//   - GET/DELETE：从路由参数（model / modelAction）或查询参数（/realtime 的
//     model）提取模型；提取不到放行，由 handler 决定是否报「model is required」。
//   - 带请求体的方法：读体（PrereadBody 回填，下游零拷贝）、提取 JSON
//     `model`/`session.model` 或 multipart `model`/`session` 后回填请求体。
//   - 拒绝：按入口协议格式返回 404，并标记运维业务限流原因
//     local_model_configuration 与 ingress 拒绝原因 model_not_allowed。
//     命中用户禁用模型时提示「对你的账号不可用」，与分组白名单的提示区分开。
func GroupModelAllowlist() gin.HandlerFunc {
	return func(c *gin.Context) {
		done := requesttiming.Observe(c.Request.Context(), "model_allowlist")
		defer done()
		apiKey, ok := GetAPIKeyFromContext(c)
		if !ok || apiKey == nil {
			done()
			c.Next()
			return
		}
		allowlistEnabled := apiKey.Group != nil && apiKey.Group.ModelAllowlistEnabled()
		deniedModels := apiKey.DeniedModelsInGroup()
		// A queued key must keep its client-written model candidates so a
		// revalidation can apply an allowlist that was enabled while it waited,
		// even though no allowlist gated the initial admission.
		captureForQueue := apiKey.ConcurrencyLimit > 0 && apiKey.Group != nil
		if !allowlistEnabled && len(deniedModels) == 0 && !captureForQueue {
			done()
			c.Next()
			return
		}
		if c.Request == nil {
			done()
			c.Next()
			return
		}

		if isResponsesWebSocketRoute(c) || IsExplicitVideoUpload(c) {
			// Responses WS 长连接由 ResponsesWebSocket 校验首帧与每个 response.create。
			done()
			c.Next()
			return
		}
		// models 收集该请求全部可被下游解析器绑定到的模型值（路径参数/查询参数
		// 单值；请求体候选集含重复键与大小写变体），逐一校验，任一未命中即拒绝。
		var models []string
		if model := groupModelAllowlistModelFromParams(c); model != "" {
			models = []string{model}
		} else {
			switch c.Request.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch:
				candidates, done := groupModelAllowlistModelsFromBody(c)
				if !done {
					// 请求体读取失败（如超限 413）已写出响应。
					return
				}
				models = candidates
			}
			if len(models) == 0 {
				// Grok Realtime 升级请求把模型固定在查询参数里。
				if model := strings.TrimSpace(c.Query("model")); model != "" {
					models = []string{model}
				}
			}
		}
		if captureForQueue && len(models) > 0 {
			c.Request = c.Request.WithContext(service.WithAPIKeyQueueRequestPermissions(c.Request.Context(), service.APIKeyQueueRequestPermissions{Models: models}))
		}
		blocked := ""
		if allowlistEnabled {
			for _, candidate := range models {
				if !apiKey.Group.ModelAllowlist.Allows(candidate) {
					blocked = candidate
					break
				}
			}
		}
		message := fmt.Sprintf("Model %q is not available for this group", blocked)
		if blocked == "" {
			if blocked = service.FirstUserGroupDeniedModel(deniedModels, models); blocked == "" {
				done()
				c.Next()
				return
			}
			message = fmt.Sprintf("Model %q is not available for your account in this group", blocked)
		}

		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
		MarkIngressRejected(c, IngressRejectModelNotAllowed)
		groupModelAllowlistErrorWriter(c)(c, http.StatusNotFound, message)
		c.Abort()
	}
}

// isResponsesWebSocketRoute 判断当前请求是否命中 OpenAI Responses WebSocket
// 入口。只有这三条路由的模型在升级后的帧里，交给 handler 逐帧校验；其他路由
// 即使携带 WebSocket Upgrade 头也必须经过本中间件校验。
func isResponsesWebSocketRoute(c *gin.Context) bool {
	if c.Request == nil || c.Request.Method != http.MethodGet {
		return false
	}
	switch c.FullPath() {
	case "/v1/responses", "/responses", "/backend-api/codex/responses":
		return true
	}
	return false
}

// groupModelAllowlistModelsFromBody 读取请求体并提取客户端模型名，随后把请求体
// 回填（PrereadBody），保证后续 handler 零拷贝重读。读取失败按现有合成中间件
// 的方式返回 400/413（返回 false 表示已写出响应并 Abort）。
//
// 下游同时存在 gjson（首个、大小写敏感）、encoding/json 绑定（末值、大小写
// 不敏感）与 multipart 表单（首/末字段）三类解析器，这里返回「任一解析器可能
// 绑定到的全部模型值」，调用方必须逐一校验，任一未命中即拒绝。
func groupModelAllowlistModelsFromBody(c *gin.Context) ([]string, bool) {
	body, ok := readAdmissionRequestBody(c)
	if !ok {
		return nil, false
	}
	return requestmodel.FromBodyCandidates(c.FullPath(), c.GetHeader("Content-Type"), body), true
}

// readAdmissionRequestBody 供准入中间件读取请求体：读完用 PrereadBody 回填，后续 handler
// 零拷贝重读。读取失败按合成中间件的方式返回 400/413 并 Abort（第二个返回值为 false）。
func readAdmissionRequestBody(c *gin.Context) ([]byte, bool) {
	body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if RejectRequestBodyReadError(c, err) {
			return nil, false
		}
		AbortWithRequestBodyReadFailure(c, "group_model_allowlist", err)
		return nil, false
	}
	requestmodel.ResetRequestBody(c.Request, body)
	return body, true
}

// groupModelAllowlistModelFromParams 从路由参数提取模型名：Gemini 原生 URL 的
// `model` / `modelAction`（去掉 `:action` 后缀）。提取不到返回空串，
// 由调用方决定是否继续读请求体或查询参数。
func groupModelAllowlistModelFromParams(c *gin.Context) string {
	if model := strings.TrimSpace(c.Param("model")); model != "" {
		return model
	}
	if modelAction := strings.TrimSpace(c.Param("modelAction")); modelAction != "" {
		modelAction = strings.TrimPrefix(modelAction, "/")
		if idx := strings.LastIndex(modelAction, ":"); idx >= 0 {
			return strings.TrimSpace(modelAction[:idx])
		}
		return modelAction
	}
	return ""
}

// groupModelAllowlistErrorWriter 按入口协议选择错误格式：
// Gemini 原生（/v1beta、/antigravity/v1beta）用 Google 格式；
// Messages 入口（含根路径别名与 /antigravity/v1）用 Anthropic 格式；
// 其余（OpenAI 兼容入口）用 OpenAI 格式。
func groupModelAllowlistErrorWriter(c *gin.Context) GatewayErrorWriter {
	path := ""
	if c.Request != nil && c.Request.URL != nil {
		path = c.Request.URL.Path
	}
	switch {
	case service.IsCustomAPIPath(path):
		return OpenAIErrorWriter
	case strings.HasPrefix(path, "/v1beta") || strings.HasPrefix(path, "/antigravity/v1beta"):
		return GoogleErrorWriter
	case strings.Contains(path, "/messages"), path == "/v1/files" && service.IsDeepseekFilesAnthropicRequest(c):
		return AnthropicErrorWriter
	default:
		return OpenAIErrorWriter
	}
}

// IsExplicitVideoUpload is scoped to the streaming MP4 store. Only its
// strict multipart parser may consume the body before its upload deadline.
func IsExplicitVideoUpload(c *gin.Context) bool {
	return c != nil && c.Request != nil && c.Request.Method == http.MethodPost && c.FullPath() == "/v1/files" &&
		strings.EqualFold(strings.TrimSpace(c.GetHeader("X-Sub2API-Video-Backend")), "codex")
}
