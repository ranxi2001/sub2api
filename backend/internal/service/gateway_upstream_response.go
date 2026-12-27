package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/gin-gonic/gin"
)

// This relay sometimes rejects the thinking envelope without identifying the field.
// Keep signed history and thinking semantics intact for the next account.
func aiwanwuThinkingRoute(account *Account, model string) bool {
	if account == nil || account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey || model != "claude-opus-5-5" {
		return false
	}
	origin, err := url.Parse(account.GetBaseURL())
	return err == nil && origin.Scheme == "https" && (strings.EqualFold(origin.Hostname(), "www.aiwanwu.cc") || strings.EqualFold(origin.Hostname(), "aiwanwu.cc"))
}

func aiwanwuThinkingFailover(c *gin.Context, account *Account, resp *http.Response, body []byte) *UpstreamFailoverError {
	if !gjson.ValidBytes(body) || gjson.GetBytes(body, "error.message").String() != "Unsupported field in thinking" {
		return nil
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{ProxyID: opsUpstreamProxyID(account), Platform: account.Platform, AccountID: account.ID, UpstreamStatusCode: resp.StatusCode, UpstreamRequestID: resp.Header.Get("x-request-id"), Kind: "failover", Message: "Unsupported field in thinking"})
	return &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: body, RequestScopedTransient: true}
}

// isClaudeCodeClient 判断请求是否来自真正的 Claude Code 客户端。
// 判定条件：
//  1. User-Agent 匹配 claude-cli/X.Y.Z（大小写不敏感）
//  2. metadata.user_id 符合 Claude Code 格式（legacy 或 JSON 格式）
//
// 只检查 metadata.user_id 非空不够严格：第三方工具（opencode 等）可能伪造 UA
// 并附带任意 metadata.user_id 字符串，从而绕过 mimicry。必须通过 ParseMetadataUserID
// 验证格式才能确认是真正的 Claude Code 客户端。
func isClaudeCodeClient(userAgent string, metadataUserID string) bool {
	if !claudeCliUserAgentRe.MatchString(userAgent) {
		return false
	}
	return ParseMetadataUserID(metadataUserID) != nil
}

func shouldUseClaudeCodeNoopDeltaKeepalive(userAgent string) bool {
	version := ExtractCLIVersion(userAgent)
	if version == "" {
		return false
	}
	return CompareVersions(version, claudeCodeNoopDeltaKeepaliveMinVersion) >= 0
}

func claudeCodeKeepaliveDeltaTypeForContentBlock(blockType string) string {
	switch blockType {
	case "text":
		return "text_delta"
	case "tool_use":
		return "input_json_delta"
	case "thinking":
		return "thinking_delta"
	default:
		return ""
	}
}

func claudeCodeKeepaliveFieldForDeltaType(deltaType string) string {
	switch deltaType {
	case "text_delta":
		return "text"
	case "input_json_delta":
		return "partial_json"
	case "thinking_delta":
		return "thinking"
	default:
		return ""
	}
}

func buildClaudeCodeNoopDeltaKeepalive(index int, deltaType string) (string, bool) {
	fieldName := claudeCodeKeepaliveFieldForDeltaType(deltaType)
	if fieldName == "" {
		return "", false
	}
	return fmt.Sprintf("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":%d,\"delta\":{\"type\":\"%s\",\"%s\":\"\"}}\n\n", index, deltaType, fieldName), true
}

func sseEventIndex(event map[string]any) (int, bool) {
	switch v := event["index"].(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	case int64:
		return int(v), true
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

// shouldRectifySignatureError 统一判断是否应触发签名整流（strip thinking blocks 并重试）。
// 根据账号类型检查对应的开关和匹配模式。
//
// mappedModel 用于按 thinking 协议族分流：passback-required (DeepSeek/Kimi/GLM 等) 上游
// 的 400 不是签名缺失问题，retry 任何 thinking 变形都会破坏「原样回传」契约——直接透传
// 错误给客户端。详见 thinking_protocol.go。
func (s *GatewayService) shouldRectifySignatureError(ctx context.Context, account *Account, respBody []byte, mappedModel string) bool {
	if !ShouldRectifyThinkingSignatureError(mappedModel) {
		return false
	}
	if account.Type == AccountTypeAPIKey {
		// API Key 账号：独立开关，一次读取配置
		settings, err := s.settingService.GetRectifierSettings(ctx)
		if err != nil || !settings.Enabled || !settings.APIKeySignatureEnabled {
			return false
		}
		// 先检查内置模式（同 OAuth），再检查自定义关键词
		if s.isThinkingBlockSignatureError(respBody) {
			return true
		}
		return matchSignaturePatterns(respBody, settings.APIKeySignaturePatterns)
	}
	// OAuth/SetupToken/Upstream/Bedrock 等：保持原有行为（内置模式 + 原开关）
	return s.isThinkingBlockSignatureError(respBody) && s.settingService.IsSignatureRectifierEnabled(ctx)
}

// isSignatureErrorPattern 仅做模式匹配，不检查开关。
// 用于已进入重试流程后的二阶段检测（此时开关已在首次调用时验证过）。
func (s *GatewayService) isSignatureErrorPattern(ctx context.Context, account *Account, respBody []byte) bool {
	if s.isThinkingBlockSignatureError(respBody) {
		return true
	}
	if account.Type == AccountTypeAPIKey {
		settings, err := s.settingService.GetRectifierSettings(ctx)
		if err != nil {
			return false
		}
		return matchSignaturePatterns(respBody, settings.APIKeySignaturePatterns)
	}
	return false
}

// matchSignaturePatterns 检查响应体是否匹配自定义关键词列表（不区分大小写）。
func matchSignaturePatterns(respBody []byte, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	bodyLower := strings.ToLower(string(respBody))
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.Contains(bodyLower, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

// isThinkingBlockSignatureError 检测是否是thinking block相关错误
// 这类错误可以通过过滤thinking blocks并重试来解决
func (s *GatewayService) isThinkingBlockSignatureError(respBody []byte) bool {
	msg := strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
	if msg == "" {
		return false
	}

	// 检测signature相关的错误（更宽松的匹配）
	// 例如: "Invalid `signature` in `thinking` block", "***.signature" 等
	if strings.Contains(msg, "signature") {
		return true
	}

	// 检测 thinking block 顺序/类型错误
	// 例如: "Expected `thinking` or `redacted_thinking`, but found `text`"
	if strings.Contains(msg, "expected") && (strings.Contains(msg, "thinking") || strings.Contains(msg, "redacted_thinking")) {
		logger.LegacyPrintf("service.gateway", "[SignatureCheck] Detected thinking block type error")
		return true
	}

	// 检测 thinking block 被修改的错误
	// 例如: "thinking or redacted_thinking blocks in the latest assistant message cannot be modified"
	if strings.Contains(msg, "cannot be modified") && (strings.Contains(msg, "thinking") || strings.Contains(msg, "redacted_thinking")) {
		logger.LegacyPrintf("service.gateway", "[SignatureCheck] Detected thinking block modification error")
		return true
	}

	// 检测空消息内容错误（可能是过滤 thinking blocks 后导致的，或客户端发送了空 text block）
	// 例如: "all messages must have non-empty content"
	//       "messages: text content blocks must be non-empty"
	if strings.Contains(msg, "non-empty content") || strings.Contains(msg, "empty content") ||
		strings.Contains(msg, "content blocks must be non-empty") {
		logger.LegacyPrintf("service.gateway", "[SignatureCheck] Detected empty content error")
		return true
	}

	// 检测 thinking block 缺少 thinking 字段的错误（跨模型切换时常见：
	// 其他模型回过的 assistant 历史里有 type=thinking 但没有 thinking 文本，
	// 喂给开启 extended thinking 的 claude 时会被拒）
	// 例如: "messages.1.content.0.thinking: each thinking block must contain thinking"
	if strings.Contains(msg, "thinking block must contain") {
		logger.LegacyPrintf("service.gateway", "[SignatureCheck] Detected thinking block missing content error")
		return true
	}

	return false
}

// isBareUpstreamRequestFailedBody 识别中转型上游在自身后端不可用/受限时回的
// 裸 400：{"error":{"code":"upstream_error","message":"Upstream request failed"}}。
// 这种响应不带任何诊断字段，说明失败属于账号级而非请求本身有错，同一份请求
// 换一个账号通常能成功。必须精确匹配 error.code=upstream_error，避免把真正的
// 参数错误（invalid_request_error）也当成可切换而在所有账号上循环重试。
func isBareUpstreamRequestFailedBody(respBody []byte) bool {
	if len(respBody) == 0 {
		return false
	}
	code := strings.ToLower(strings.TrimSpace(gjson.GetBytes(respBody, "error.code").String()))
	if code != "upstream_error" {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(gjson.GetBytes(respBody, "error.message").String()))
	return strings.Contains(msg, "upstream request failed")
}

// isNoAvailableAccountsBody 识别中转型上游在自身号池无可用账号时回的 400：
// 错误信息含 "No available accounts"。这是明确的账号池级故障而非请求参数错误，
// 同一份请求换一个账号通常能成功；若按 400 直接透传，下游也无法兜底重试。
// 因此该类 400 无条件触发 failover，不依赖 gateway.failover_on_400 开关。
// 只匹配结构化错误信息字段，避免回显的请求内容误触发；纯文本响应才扫全文。
// IsNoAvailableAccountsBody 是 isNoAvailableAccountsBody 的导出版本，供 handler
// 在 failover 耗尽时把最终响应映射为 503 而非透传上游 400。
func IsNoAvailableAccountsBody(respBody []byte) bool {
	return isNoAvailableAccountsBody(respBody)
}

func isNoAvailableAccountsBody(respBody []byte) bool {
	if len(respBody) == 0 {
		return false
	}
	match := func(v string) bool {
		return strings.Contains(strings.ToLower(v), "no available accounts")
	}
	for _, path := range []string{"error.message", "response.error.message", "message"} {
		if match(gjson.GetBytes(respBody, path).String()) {
			return true
		}
	}
	return !gjson.ValidBytes(respBody) && match(string(respBody))
}

func (s *GatewayService) shouldFailoverOn400(respBody []byte) bool {
	// 只对"可能是兼容性差异导致"的 400 允许切换，避免无意义重试。
	// 默认保守：无法识别则不切换。
	if isBareUpstreamRequestFailedBody(respBody) || isNoAvailableAccountsBody(respBody) {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
	if msg == "" {
		return false
	}

	// 缺少/错误的 beta header：换账号/链路可能成功（尤其是混合调度时）。
	// 更精确匹配 beta 相关的兼容性问题，避免误触发切换。
	if strings.Contains(msg, "anthropic-beta") ||
		strings.Contains(msg, "beta feature") ||
		strings.Contains(msg, "requires beta") {
		return true
	}

	// thinking/tool streaming 等兼容性约束（常见于中间转换链路）
	if strings.Contains(msg, "thinking") || strings.Contains(msg, "thought_signature") || strings.Contains(msg, "signature") {
		return true
	}
	if strings.Contains(msg, "tool_use") || strings.Contains(msg, "tool_result") || strings.Contains(msg, "tools") {
		return true
	}

	// 兼容型上游（多为中转池）在「当前账号不支持本次请求形态」时会回
	// "The request could not be processed. Please check the request parameters."
	// 同一份请求换一个账号往往能成功，属于账号级失败而非请求本身有错，
	// 与 OpenAI 路径（isOpenAITransientProcessingError）保持一致地允许切换，
	// 避免被当作参数错误直接回给客户端。
	if strings.Contains(msg, "the request could not be processed") {
		return true
	}

	return false
}

// sanitizeStreamError 返回不含网络地址的客户端可见错误描述。
// 默认 (*net.OpError).Error() 会拼接 Source/Addr 字段，泄露内部 IP/端口与上游
// 服务器地址（例如 "read tcp 10.0.0.1:54321->52.1.2.3:443: read: connection
// reset by peer"）。该函数只保留可识别的错误类别，原始 err 仍在调用点写入日志。
func sanitizeStreamError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected EOF"
	case errors.Is(err, io.EOF):
		return "EOF"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline exceeded"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection reset by peer"
	case errors.Is(err, syscall.ECONNABORTED):
		return "connection aborted"
	case errors.Is(err, syscall.ETIMEDOUT):
		return "connection timed out"
	case errors.Is(err, syscall.EPIPE):
		return "broken pipe"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	}
	var netErr *net.OpError
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			if netErr.Op != "" {
				return netErr.Op + " timeout"
			}
			return "i/o timeout"
		}
		if netErr.Op != "" {
			return netErr.Op + " network error"
		}
	}
	return "upstream connection error"
}

// ExtractUpstreamErrorMessage 从上游响应体中提取错误消息
// 支持 Claude 风格的错误格式：{"type":"error","error":{"type":"...","message":"..."}}
func ExtractUpstreamErrorMessage(body []byte) string {
	return extractUpstreamErrorMessage(body)
}

// SanitizeUpstreamErrorMessage redacts sensitive query parameter values before
// an upstream error message is recorded or returned to a client.
func SanitizeUpstreamErrorMessage(message string) string {
	return sanitizeUpstreamErrorMessage(message)
}

func extractUpstreamErrorMessage(body []byte) string {
	// Claude 风格：{"type":"error","error":{"type":"...","message":"..."}}
	if m := gjson.GetBytes(body, "error.message").String(); strings.TrimSpace(m) != "" {
		inner := strings.TrimSpace(m)
		// 有些上游会把完整 JSON 作为字符串塞进 message
		if strings.HasPrefix(inner, "{") {
			if innerMsg := gjson.Get(inner, "error.message").String(); strings.TrimSpace(innerMsg) != "" {
				return innerMsg
			}
		}
		return m
	}

	// ChatGPT 内部 API 风格：{"detail":"..."}
	if d := gjson.GetBytes(body, "detail").String(); strings.TrimSpace(d) != "" {
		return d
	}

	// 兜底：尝试顶层 message
	return gjson.GetBytes(body, "message").String()
}

func extractUpstreamErrorCode(body []byte) string {
	if code := strings.TrimSpace(gjson.GetBytes(body, "error.code").String()); code != "" {
		return code
	}

	inner := strings.TrimSpace(gjson.GetBytes(body, "error.message").String())
	if !strings.HasPrefix(inner, "{") {
		return ""
	}

	if code := strings.TrimSpace(gjson.Get(inner, "error.code").String()); code != "" {
		return code
	}

	if lastBrace := strings.LastIndex(inner, "}"); lastBrace >= 0 {
		if code := strings.TrimSpace(gjson.Get(inner[:lastBrace+1], "error.code").String()); code != "" {
			return code
		}
	}

	return ""
}

func isCountTokensUnsupported404(statusCode int, body []byte) bool {
	if statusCode != http.StatusNotFound {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	if msg == "" {
		return false
	}
	if strings.Contains(msg, "/v1/messages/count_tokens") {
		return true
	}
	return strings.Contains(msg, "count_tokens") && strings.Contains(msg, "not found")
}

func (s *GatewayService) readUpstreamErrorBody(resp *http.Response) ([]byte, error) {
	if resp == nil || resp.Body == nil {
		return nil, nil
	}
	limit := gatewayUpstreamErrorBodyReadLimit
	if s != nil && s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody && s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes > int(limit) {
		limit = int64(s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

const anthropicRequestTooLargeMessage = "Request body is too large. Anthropic Messages requests are limited to 32 MiB. Reduce the request size and try again."

const AnthropicModelUnavailableReason GatewayFailureReason = "anthropic_model_unavailable"

// A relay can reject a model offered by a different account in the same local group.
func (s *GatewayService) anthropicModelNotFoundFailover(c *gin.Context, account *Account, resp *http.Response) *UpstreamFailoverError {
	if account == nil || account.Platform != PlatformAnthropic || resp == nil || resp.StatusCode != http.StatusNotFound || resp.Body == nil {
		return nil
	}
	body, err := s.readUpstreamErrorBody(resp)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || !gjson.ValidBytes(body) {
		return nil
	}
	message := extractUpstreamErrorMessage(body)
	code := extractUpstreamErrorCode(body)
	kind := gjson.GetBytes(body, "error.type").String()
	if !IsOpsModelCapabilityRejection(resp.StatusCode, 0, message) &&
		code != "model_not_found" && kind != "model_not_found" && code != "model_not_supported" && kind != "model_not_supported" {
		return nil
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
		ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
		Kind: "failover", UpstreamStatusCode: resp.StatusCode, UpstreamRequestID: resp.Header.Get("x-request-id"),
		Message: sanitizeUpstreamErrorMessage(message),
	})
	return &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: body, Reason: AnthropicModelUnavailableReason}
}

var errAnthropicRequestTooLarge = errors.New("anthropic request body too large")

func isAnthropicRequestTooLarge(account *Account, resp *http.Response) bool {
	if account == nil || account.Platform != PlatformAnthropic || resp == nil || resp.StatusCode != http.StatusRequestEntityTooLarge {
		return false
	}
	// Bedrock and Vertex have separate limits and protocol handling.
	return account.Type == AccountTypeAPIKey || account.IsAnthropicOAuthOrSetupToken()
}

// handleAnthropicRequestTooLarge owns the rejected response body and returns a
// terminal error, never a failover error. Neither account policies nor error
// passthrough rules may turn this request rejection into retries or an outage.
func handleAnthropicRequestTooLarge(c *gin.Context, resp *http.Response) (*ForwardResult, error) {
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	if c.Request != nil && c.Request.Context().Err() != nil {
		return nil, c.Request.Context().Err()
	}
	setOpsUpstreamError(c, http.StatusRequestEntityTooLarge, anthropicRequestTooLargeMessage, "")
	MarkOpsRequestScopedError(c, "request_too_large")
	MarkResponseCommitted(c)
	payload := `{"type":"error","error":{"type":"request_too_large","message":` + strconv.Quote(anthropicRequestTooLargeMessage) + `}}`
	if !c.Writer.Written() {
		c.Data(http.StatusRequestEntityTooLarge, "application/json", []byte(payload))
		return nil, errAnthropicRequestTooLarge
	}

	// Flushed headers alone commit HTTP status. Record the logical 413 and
	// append one terminal event only when the existing response is an SSE stream.
	MarkOpsStreamErrorValue(c, OpsStreamError{
		ErrType:        "request_too_large",
		Message:        anthropicRequestTooLargeMessage,
		IntendedStatus: http.StatusRequestEntityTooLarge,
		RequestScoped:  true,
	})
	if strings.HasPrefix(strings.ToLower(c.Writer.Header().Get("Content-Type")), "text/event-stream") {
		if _, err := fmt.Fprintf(c.Writer, "event: error\ndata: %s\n\n", payload); err != nil {
			_ = c.Error(err)
		}
		c.Writer.Flush()
	}
	return nil, errAnthropicRequestTooLarge
}

func (s *GatewayService) handleErrorResponse(ctx context.Context, resp *http.Response, c *gin.Context, account *Account, requestedModel ...string) (*ForwardResult, error) {
	if isAnthropicRequestTooLarge(account, resp) {
		return handleAnthropicRequestTooLarge(c, resp)
	}
	if s.interceptAnthropicContextRejection(c, account, resp) {
		return nil, errGatewayContextRejection
	}
	// Upstream returned a non-success HTTP status; count Ollama Cloud / OpenCode Go activity.
	scheduleOllamaCloudUsageActivity(s.deferredService, account)
	scheduleOpenCodeGoUsageActivity(s.deferredService, account)
	body, readErr := s.readUpstreamErrorBody(resp)
	if readErr != nil {
		// 读取失败时 body 可能被截断，错误分类会基于不完整数据；记录日志以便排查，
		// 避免静默吞掉导致误判。
		logger.LegacyPrintf("service.gateway", "[Forward] Failed to fully read upstream error body: Account=%d(%s) Status=%d err=%v",
			account.ID, account.Name, resp.StatusCode, readErr)
	}

	// 调试日志：打印上游错误响应
	logger.LegacyPrintf("service.gateway", "[Forward] Upstream error (non-retryable): Account=%d(%s) Status=%d RequestID=%s Body=%s",
		account.ID, account.Name, resp.StatusCode, resp.Header.Get("x-request-id"), truncateString(string(body), 1000))

	upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(body))
	upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)

	// Print a compact upstream request fingerprint when we hit the Claude Code OAuth
	// credential scope error. This avoids requiring env-var tweaks in a fixed deploy.
	if isClaudeCodeCredentialScopeError(upstreamMsg) && c != nil {
		if line := claudeMimicDebugLineFromContext(c); strings.TrimSpace(line) != "" {
			logger.LegacyPrintf("service.gateway", "[ClaudeMimicDebugOnError] status=%d request_id=%s %s",
				resp.StatusCode,
				resp.Header.Get("x-request-id"),
				line,
			)
		}
	}

	// Enrich Ops error logs with upstream status + message, and optionally a truncated body snippet.
	upstreamDetail := ""
	if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
		if maxBytes <= 0 {
			maxBytes = 2048
		}
		upstreamDetail = truncateString(string(body), maxBytes)
	}
	setOpsUpstreamError(c, resp.StatusCode, upstreamMsg, upstreamDetail)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		UpstreamStatusCode: resp.StatusCode,
		UpstreamRequestID:  resp.Header.Get("x-request-id"),
		Kind:               "http_error",
		Message:            upstreamMsg,
		Detail:             upstreamDetail,
	})

	safeguardHit := MarkClaudeSafeguardError(c, claudeAccountPlatform(account), resp.StatusCode, body, nil)

	// 处理上游错误，标记账号状态（请求级 Safeguard 拦截不冷却/禁用账号，避免自定义规则误伤）
	shouldDisable := false
	if !safeguardHit && s.rateLimitService != nil {
		if len(requestedModel) > 0 {
			shouldDisable = s.rateLimitService.HandleUpstreamError(ctx, account, resp.StatusCode, resp.Header, body, requestedModel[0])
		} else {
			shouldDisable = s.rateLimitService.HandleUpstreamError(ctx, account, resp.StatusCode, resp.Header, body)
		}
	}
	if shouldDisable {
		return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: body}
	}

	MarkResponseCommitted(c)

	// 记录上游错误响应体摘要便于排障（可选：由配置控制；不回显到客户端）
	if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		logger.LegacyPrintf("service.gateway",
			"Upstream error %d (account=%d platform=%s type=%s): %s",
			resp.StatusCode,
			account.ID,
			account.Platform,
			account.Type,
			truncateForLog(body, s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes),
		)
	}

	// 非 failover 错误也支持错误透传规则匹配。
	if status, errType, errMsg, matched := applyErrorPassthroughRule(
		c,
		account.Platform,
		resp.StatusCode,
		body,
		http.StatusBadGateway,
		"upstream_error",
		"Upstream request failed",
	); matched {
		writeGatewayErrorResponse(c, status, errType, errMsg)

		summary := upstreamMsg
		if summary == "" {
			summary = errMsg
		}
		if summary == "" {
			return nil, fmt.Errorf("upstream error: %d (passthrough rule matched)", resp.StatusCode)
		}
		return nil, fmt.Errorf("upstream error: %d (passthrough rule matched) message=%s", resp.StatusCode, summary)
	}

	// 根据状态码返回适当的自定义错误响应（不透传上游详细信息）
	var errType, errMsg string
	var statusCode int

	switch resp.StatusCode {
	case 400:
		if gatewaySSEStarted(c) {
			errType := strings.TrimSpace(gjson.GetBytes(body, "error.type").String())
			if errType == "" {
				errType = "invalid_request_error"
			}
			message := upstreamMsg
			if message == "" {
				message = "Upstream rejected the request"
			}
			errType, message = clientFacingUpstreamErrorPayload(errType, message, string(body))
			writeGatewayErrorResponse(c, http.StatusBadRequest, errType, message)
		} else if redacted, leaked := redactClientVisibleErrorBody(body); leaked {
			// 400 是唯一原样透传 body 的状态码，上游把余额或内部地址挂在 400 上
			// 时会直接泄露给客户；命中时整段改写成不含内部信息的错误体。
			c.Data(http.StatusBadRequest, "application/json", redacted)
		} else {
			c.Data(http.StatusBadRequest, "application/json", body)
		}
		summary := upstreamMsg
		if summary == "" {
			summary = truncateForLog(body, 512)
		}
		if summary == "" {
			return nil, fmt.Errorf("upstream error: %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("upstream error: %d message=%s", resp.StatusCode, summary)
	case 401:
		statusCode = http.StatusBadGateway
		errType = "upstream_error"
		errMsg = "Upstream authentication failed, please contact administrator"
	case 403:
		statusCode = http.StatusBadGateway
		errType = "upstream_error"
		errMsg = "Upstream access forbidden, please contact administrator"
	case 429:
		statusCode = http.StatusTooManyRequests
		errType = "rate_limit_error"
		errMsg = "Upstream rate limit exceeded, please retry later"
	case 529:
		statusCode = http.StatusServiceUnavailable
		errType = "overloaded_error"
		errMsg = "Upstream service overloaded, please retry later"
	case 500, 502, 503, 504:
		// Bedrock 内容过滤是请求级的确定性结果，按请求错误返回，客户端不应原样重试。
		if account.IsBedrock() && isBedrockContentFilterError(resp.StatusCode, body) && upstreamMsg != "" {
			statusCode = http.StatusBadRequest
			errType = "invalid_request_error"
			errMsg = upstreamMsg
			break
		}
		statusCode = http.StatusBadGateway
		errType = "upstream_error"
		errMsg = "Upstream service temporarily unavailable"
	default:
		statusCode = http.StatusBadGateway
		errType = "upstream_error"
		errMsg = "Upstream request failed"
	}

	// 返回自定义错误响应
	writeGatewayErrorResponse(c, statusCode, errType, errMsg)

	if upstreamMsg == "" {
		return nil, fmt.Errorf("upstream error: %d", resp.StatusCode)
	}
	return nil, fmt.Errorf("upstream error: %d message=%s", resp.StatusCode, upstreamMsg)
}

// handleRetryExhaustedSideEffects 在重试耗尽后标记账号状态；requestedModel 是实际发往上游的模型，
// 临时不可调度规则据此按模型隔离。
func (s *GatewayService) handleRetryExhaustedSideEffects(ctx context.Context, resp *http.Response, account *Account, requestedModel ...string) {
	body, _ := s.readUpstreamErrorBody(resp)
	statusCode := resp.StatusCode

	// OAuth/Setup Token 账号的 403：标记账号异常
	if account.IsOAuth() && statusCode == 403 {
		if len(requestedModel) > 0 {
			s.rateLimitService.HandleUpstreamError(ctx, account, statusCode, resp.Header, body, requestedModel[0])
		} else {
			s.rateLimitService.HandleUpstreamError(ctx, account, statusCode, resp.Header, body)
		}
		logger.LegacyPrintf("service.gateway", "Account %d: marked as error after %d retries for status %d", account.ID, maxRetryAttempts, statusCode)
	} else {
		// API Key 未配置错误码：不标记账号状态
		logger.LegacyPrintf("service.gateway", "Account %d: upstream error %d after %d retries (not marking account)", account.ID, statusCode, maxRetryAttempts)
	}
}

func (s *GatewayService) handleFailoverSideEffects(ctx context.Context, resp *http.Response, account *Account, requestedModel ...string) {
	body, _ := s.readUpstreamErrorBody(resp)
	if len(requestedModel) > 0 {
		s.rateLimitService.HandleUpstreamError(ctx, account, resp.StatusCode, resp.Header, body, requestedModel[0])
		return
	}
	s.rateLimitService.HandleUpstreamError(ctx, account, resp.StatusCode, resp.Header, body)
}

// handleRetryExhaustedError 处理重试耗尽后的错误
// OAuth 403：标记账号异常
// API Key 未配置错误码：仅返回错误，不标记账号
func (s *GatewayService) handleRetryExhaustedError(ctx context.Context, resp *http.Response, c *gin.Context, account *Account, requestedModel ...string) (*ForwardResult, error) {
	MarkResponseCommitted(c)
	// Capture upstream error body before side-effects consume the stream.
	respBody, _ := s.readUpstreamErrorBody(resp)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(respBody))

	s.handleRetryExhaustedSideEffects(ctx, resp, account, requestedModel...)

	upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
	upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)

	if isClaudeCodeCredentialScopeError(upstreamMsg) && c != nil {
		if line := claudeMimicDebugLineFromContext(c); strings.TrimSpace(line) != "" {
			logger.LegacyPrintf("service.gateway", "[ClaudeMimicDebugOnError] status=%d request_id=%s %s",
				resp.StatusCode,
				resp.Header.Get("x-request-id"),
				line,
			)
		}
	}

	upstreamDetail := ""
	if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
		if maxBytes <= 0 {
			maxBytes = 2048
		}
		upstreamDetail = truncateString(string(respBody), maxBytes)
	}
	setOpsUpstreamError(c, resp.StatusCode, upstreamMsg, upstreamDetail)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		UpstreamStatusCode: resp.StatusCode,
		UpstreamRequestID:  resp.Header.Get("x-request-id"),
		Kind:               "retry_exhausted",
		Message:            upstreamMsg,
		Detail:             upstreamDetail,
	})

	if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		logger.LegacyPrintf("service.gateway",
			"Upstream error %d retries_exhausted (account=%d platform=%s type=%s): %s",
			resp.StatusCode,
			account.ID,
			account.Platform,
			account.Type,
			truncateForLog(respBody, s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes),
		)
	}

	if status, errType, errMsg, matched := applyErrorPassthroughRule(
		c,
		account.Platform,
		resp.StatusCode,
		respBody,
		http.StatusBadGateway,
		"upstream_error",
		"Upstream request failed after retries",
	); matched {
		writeGatewayErrorResponse(c, status, errType, errMsg)

		summary := upstreamMsg
		if summary == "" {
			summary = errMsg
		}
		if summary == "" {
			return nil, fmt.Errorf("upstream error: %d (retries exhausted, passthrough rule matched)", resp.StatusCode)
		}
		return nil, fmt.Errorf("upstream error: %d (retries exhausted, passthrough rule matched) message=%s", resp.StatusCode, summary)
	}

	// 返回统一的重试耗尽错误响应
	writeGatewayErrorResponse(c, http.StatusBadGateway, "upstream_error", "Upstream request failed after retries")

	if upstreamMsg == "" {
		return nil, fmt.Errorf("upstream error: %d (retries exhausted)", resp.StatusCode)
	}
	return nil, fmt.Errorf("upstream error: %d (retries exhausted) message=%s", resp.StatusCode, upstreamMsg)
}

func gatewaySSEStarted(c *gin.Context) bool {
	return c.Writer.Written() && strings.HasPrefix(strings.ToLower(c.Writer.Header().Get("Content-Type")), "text/event-stream")
}

// A concurrency or user-message queue may have already flushed a keepalive.
// In that case the HTTP status is fixed, and a JSON body would be lost by SSE clients.
func writeGatewayErrorResponse(c *gin.Context, status int, errType, message string) {
	payload := gin.H{
		"type": "error",
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	}
	if gatewaySSEStarted(c) {
		MarkOpsStreamError(c, errType, message, status)
		c.SSEvent("error", payload)
		c.Writer.Flush()
		return
	}
	c.JSON(status, payload)
}

// streamingResult 流式响应结果
type streamingResult struct {
	passthroughUsage *AnthropicPayloadUsage
	usageUnavailable bool // No upstream usage fields were observed; explicit zero remains available.
	usage            *ClaudeUsage
	firstTokenMs     *int
	clientDisconnect bool // 客户端是否在流式传输过程中断开
}

// hasObservedTokens 报告流式过程中是否已观测到任何上游计量的 token。
func (u *ClaudeUsage) hasObservedTokens() bool {
	if u == nil {
		return false
	}
	return u.compaction != nil || u.InputTokens > 0 || u.OutputTokens > 0 ||
		u.CacheCreationInputTokens > 0 || u.CacheReadInputTokens > 0 ||
		u.CacheCreation5mTokens > 0 || u.CacheCreation1hTokens > 0 ||
		u.ImageOutputTokens > 0
}

// partialStreamUsageResult 在流式转发中途出错时，把已观测到 usage 的部分结果包装为
// ForwardResult（与错误一起返回给 handler 记录）。上游一旦下发过 message_start，
// input/cache token 就已计量，直接丢弃会让请求完全漏记漏计费（issue #5148）。
// 无已观测 usage 时返回 nil。
//
// 不变式：UpstreamFailoverError 必须保持 result=nil——failover 重试成功后按成功请求
// 计费，若同时返回部分 usage 会造成双重计费，此处显式拦截兜底。
func partialStreamUsageResult(c *gin.Context, resp *http.Response, streamResult *streamingResult, model, upstreamModel string, startTime time.Time, err error) *ForwardResult {
	if streamResult == nil || !streamResult.usage.hasObservedTokens() {
		return nil
	}
	var failoverErr *UpstreamFailoverError
	if errors.As(err, &failoverErr) {
		return nil
	}
	return &ForwardResult{
		RequestID:                     resp.Header.Get("x-request-id"),
		UpstreamHeaders:               resp.Header,
		Usage:                         *streamResult.usage,
		Model:                         model,
		UpstreamModel:                 upstreamModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
		Stream:                        true,
		Duration:                      time.Since(startTime),
		FirstTokenMs:                  streamResult.firstTokenMs,
		ClientDisconnect:              streamResult.clientDisconnect,
	}
}

// FlushGatewayResponse preserves Gin header bookkeeping while exposing transport
// flush errors. Gin's Flush discards errors, so unwrap transparent middleware.
// Wrappers with lifecycle guards should delegate through FlushError instead.
func FlushGatewayResponse(w gin.ResponseWriter) error {
	w.WriteHeaderNow()
	var target http.ResponseWriter = w
	for {
		if f, ok := target.(interface{ FlushError() error }); ok {
			return f.FlushError()
		}
		if u, ok := target.(interface{ Unwrap() http.ResponseWriter }); ok {
			target = u.Unwrap()
			continue
		}
		return http.NewResponseController(target).Flush()
	}
}

// SSE fast-path predicates. Package-level byte slices keep the per-event
// checks allocation-free.
var (
	sseUsageFieldBytes       = []byte(`"usage"`)
	sseMessageFieldBytes     = []byte(`"message"`)
	sseModelFieldBytes       = []byte(`"model"`)
	sseMessageStopValueBytes = []byte(`"message_stop"`)
)

// sseEventNeedsJSONParse reports whether an Anthropic SSE data line must be
// decoded into map[string]any. Most stream events (content_block_delta, ping,
// etc.) are forwarded verbatim; decoding them only adds allocations and GC
// pressure on the hot path.
func sseEventNeedsJSONParse(eventName string, data []byte, useNoopDeltaKeepalive, needModelReplace bool) bool {
	eventName = strings.ToLower(strings.TrimSpace(eventName))
	if eventName == "" || eventName == "message_start" || eventName == "message_delta" {
		return true
	}
	if bytes.IndexByte(data, '\\') >= 0 {
		return true
	}
	if useNoopDeltaKeepalive {
		switch eventName {
		case "content_block_start", "content_block_delta", "content_block_stop", "message_stop":
			return true
		}
	}
	if needModelReplace && bytes.Contains(data, sseMessageFieldBytes) {
		return true
	}
	return bytes.Contains(data, sseUsageFieldBytes)
}

func (s *GatewayService) handleStreamingResponse(ctx context.Context, resp *http.Response, c *gin.Context, account *Account, startTime time.Time, originalModel, mappedModel string, mimicClaudeCode bool) (*streamingResult, error) {
	// Stop the upstream read as soon as forwarding ends, including silent upstreams.
	defer func() { _ = resp.Body.Close() }()
	observer := upstreamResponseModelObserverFromContext(c)
	if observer == nil {
		observer = beginUpstreamResponseModelObservation(c)
	}
	// 更新5h窗口状态
	s.rateLimitService.UpdateSessionWindow(ctx, account, resp.Header)

	// Install upstream headers only for the attempt that writes the downstream response.
	prepareHeaders := sync.OnceFunc(func() {
		if s.responseHeaderFilter != nil {
			responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
		}

		// 设置SSE响应头
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")

		// 透传其他响应头
		if v := resp.Header.Get("x-request-id"); v != "" {
			c.Header("x-request-id", v)
		}
	})

	w := c.Writer

	usage := &ClaudeUsage{}
	var firstTokenMs *int
	scanner := bufio.NewScanner(resp.Body)
	scanner.Split(anthropicSSELineSplit())
	// 设置更大的buffer以处理长行
	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	scanBuf := getSSEScannerBuf64K()
	scanner.Buffer(scanBuf[:0], maxLineSize)

	type scanEvent struct {
		line string
		err  error
	}
	// 独立 goroutine 读取上游，避免读取阻塞导致超时/keepalive无法处理
	events := make(chan scanEvent, 16)
	done := make(chan struct{})
	sendEvent := func(ev scanEvent) bool {
		select {
		case events <- ev:
			return true
		case <-done:
			return false
		}
	}
	var lastReadAt int64
	atomic.StoreInt64(&lastReadAt, time.Now().UnixNano())
	go func(scanBuf *sseScannerBuf64K) {
		defer putSSEScannerBuf64K(scanBuf)
		defer close(events)
		for scanner.Scan() {
			atomic.StoreInt64(&lastReadAt, time.Now().UnixNano())
			if !sendEvent(scanEvent{line: scanner.Text()}) {
				return
			}
		}
		if err := scanner.Err(); err != nil {
			_ = sendEvent(scanEvent{err: err})
		}
	}(scanBuf)
	defer close(done)

	streamInterval := time.Duration(0)
	if s.cfg != nil && s.cfg.Gateway.StreamDataIntervalTimeout > 0 {
		streamInterval = time.Duration(s.cfg.Gateway.StreamDataIntervalTimeout) * time.Second
	}
	// 仅监控上游数据间隔超时，避免下游写入阻塞导致误判
	var intervalTicker *time.Ticker
	if streamInterval > 0 {
		intervalTicker = time.NewTicker(streamInterval)
		defer intervalTicker.Stop()
	}
	var intervalCh <-chan time.Time
	if intervalTicker != nil {
		intervalCh = intervalTicker.C
	}

	// 下游 keepalive：防止代理/Cloudflare Tunnel 因连接空闲而断开
	keepaliveInterval := time.Duration(0)
	if s.cfg != nil && s.cfg.Gateway.StreamKeepaliveInterval > 0 {
		keepaliveInterval = time.Duration(s.cfg.Gateway.StreamKeepaliveInterval) * time.Second
	}
	var keepaliveTimer *time.Timer
	if keepaliveInterval > 0 {
		keepaliveTimer = time.NewTimer(keepaliveInterval)
		defer keepaliveTimer.Stop()
	}
	var keepaliveCh <-chan time.Time
	if keepaliveTimer != nil {
		keepaliveCh = keepaliveTimer.C
	}
	lastDataAt := time.Now()
	resetKeepaliveTimer := func() {
		if keepaliveTimer == nil {
			return
		}
		if !keepaliveTimer.Stop() {
			select {
			case <-keepaliveTimer.C:
			default:
			}
		}
		keepaliveTimer.Reset(keepaliveInterval)
	}

	// 仅发送一次错误事件，避免多次写入导致协议混乱（写失败时尽力通知客户端）。
	// 事件格式遵循 Anthropic SSE 标准：{"type":"error","error":{"type":<reason>,"message":<message>}}
	// 这样 Anthropic SDK / Claude Code 等客户端能按标准 error 类型解析，UI 能显示具体错误文案，
	// 服务端 ExtractUpstreamErrorMessage 也能从透传的 body 中提取 message。
	errorEventSent := false
	sendErrorEvent := func(reason, message string) error {
		if errorEventSent {
			return nil
		}
		errorEventSent = true
		if message == "" {
			message = reason
		}
		body, err := json.Marshal(map[string]any{
			"type": "error",
			"error": map[string]string{
				"type":    reason,
				"message": message,
			},
		})
		if err != nil {
			// json.Marshal 不可能在已知 string-only 输入上失败，保守 fallback
			body = []byte(fmt.Sprintf(`{"type":"error","error":{"type":%q,"message":%q}}`, reason, message))
		}
		prepareHeaders()
		if _, err := fmt.Fprintf(w, "event: error\ndata: %s\n\n", body); err != nil {
			return err
		}
		return FlushGatewayResponse(w)
	}

	needModelReplace := originalModel != mappedModel
	clientModel := compositeClientModel(ctx, "")
	status := &anthropicCompatStream{body: resp.Body, maxLineSize: maxLineSize, pump: &anthropicNativeLinePump{interval: streamInterval}}
	toolMarkupGuard := newAnthropicTextToolMarkupGuard(c)
	toolNameRestorer := newToolNameStreamRestorer(toolNameRewriteFromContext(c))
	var terminalFrames strings.Builder
	pendingBytes := 0
	useNoopDeltaKeepalive := c != nil && c.Request != nil && shouldUseClaudeCodeNoopDeltaKeepalive(c.GetHeader("User-Agent"))
	noopDeltaKeepaliveBlockIndex := -1
	noopDeltaKeepaliveDeltaType := ""

	pendingEventLines := make([]string, 0, 4)
	sawUpstreamLine := false

	var sseAssembler anthropicSSEFrameAssembler
	processSSEEvent := func(lines []string) ([]string, string, bool, *sseUsagePatch, error) {
		if len(lines) == 0 {
			return nil, "", false, nil, nil
		}

		sseAssembler = anthropicSSEFrameAssembler{}
		for _, line := range lines {
			if _, _, _, err := sseAssembler.line(line, maxLineSize); err != nil {
				return nil, "", false, nil, err
			}
		}
		eventName, dataLine, ready, _ := sseAssembler.line("", maxLineSize)
		if !ready {
			if knownAnthropicStreamEvent(eventName) {
				return nil, "", false, nil, nil
			}
			return []string{strings.Join(lines, "\n") + "\n\n"}, "", false, nil, nil
		}
		if strings.TrimSpace(dataLine) == "[DONE]" {
			return nil, "", false, nil, nil
		}
		decoded, known := status.decodeFrame(eventName, dataLine)
		if status.protocolFailure != "" {
			return nil, "", false, nil, errors.New("stream usage incomplete: " + status.protocolFailure)
		}
		if !known {
			return []string{strings.Join(lines, "\n") + "\n\n"}, "", false, nil, nil
		}
		status.observeWithUsage(&decoded, dataLine, usage)
		if decoded.Type == "error" {
			return nil, dataLine, false, nil, &sseStreamErrorEventError{RawData: dataLine}
		}
		holdTerminal := decoded.Type == "message_stop" || (decoded.Type == "message_delta" && decoded.Delta != nil && decoded.Delta.StopReason != "")

		// Update noop-delta keepalive tracking directly from the already-decoded
		// frame so content_block_delta/start/stop/message_stop can take the
		// zero-map-decode fast path below.
		if useNoopDeltaKeepalive {
			switch decoded.Type {
			case "content_block_start":
				if decoded.Index != nil && *decoded.Index >= 0 {
					noopDeltaKeepaliveBlockIndex = -1
					noopDeltaKeepaliveDeltaType = ""
					if decoded.ContentBlock != nil {
						if deltaType := claudeCodeKeepaliveDeltaTypeForContentBlock(decoded.ContentBlock.Type); deltaType != "" {
							noopDeltaKeepaliveBlockIndex = *decoded.Index
							noopDeltaKeepaliveDeltaType = deltaType
						}
					}
				}
			case "content_block_delta":
				if decoded.Index != nil && *decoded.Index >= 0 && decoded.Delta != nil {
					if claudeCodeKeepaliveFieldForDeltaType(decoded.Delta.Type) != "" {
						noopDeltaKeepaliveBlockIndex = *decoded.Index
						noopDeltaKeepaliveDeltaType = decoded.Delta.Type
					}
				}
			case "content_block_stop":
				if decoded.Index != nil && *decoded.Index == noopDeltaKeepaliveBlockIndex {
					noopDeltaKeepaliveBlockIndex = -1
					noopDeltaKeepaliveDeltaType = ""
				}
			case "message_stop":
				noopDeltaKeepaliveBlockIndex = -1
				noopDeltaKeepaliveDeltaType = ""
			}
		}

		if eventName == "error" || (eventName == "" && strings.HasPrefix(strings.TrimSpace(dataLine), "{") && strings.EqualFold(strings.TrimSpace(gjson.Get(dataLine, "type").String()), "error")) {
			return nil, dataLine, false, nil, &sseStreamErrorEventError{RawData: dataLine}
		}

		// Canonical single data line preserves valid SSE after multi-data input.
		if strings.ContainsAny(dataLine, "\n\r") {
			var compact bytes.Buffer
			if err := json.Compact(&compact, []byte(dataLine)); err == nil {
				dataLine = compact.String()
			}
		}

		dataLineBytes := []byte(dataLine)
		if !sseEventNeedsJSONParse(eventName, dataLineBytes, false, needModelReplace) &&
			!toolMarkupGuard.needsInspection(decoded.Type) {
			// Fast path: the event is forwarded verbatim. Skip the map decode and
			// only do the cheap observations that still need the raw payload.
			if jsonMayContain(dataLineBytes, sseModelFieldBytes) {
				observer.ObserveAnthropic(dataLineBytes)
			}
			MarkClaudeRefusalPayload(c, claudeAccountPlatform(account), dataLineBytes, usage)
			if decoded.Type == "message_stop" || strings.EqualFold(eventName, "message_stop") || bytes.Contains(dataLineBytes, sseMessageStopValueBytes) {
				if anthropicStreamEventIsTerminal(eventName, dataLine) {
					status.sawTerminal = true
				}
			}
			block := ""
			if eventName != "" {
				block = "event: " + eventName + "\n"
			}
			block += "data: " + dataLine + "\n\n"
			return []string{block}, dataLine, holdTerminal, nil, nil
		}

		var event map[string]any
		if err := json.Unmarshal(dataLineBytes, &event); err != nil {
			// JSON 解析失败，直接透传原始数据
			block := ""
			if eventName != "" {
				block = "event: " + eventName + "\n"
			}
			block += "data: " + dataLine + "\n\n"
			return []string{block}, dataLine, holdTerminal, nil, nil
		}

		eventType, _ := event["type"].(string)
		if jsonMayContain(dataLineBytes, sseModelFieldBytes) {
			observer.ObserveAnthropic(dataLineBytes)
		}
		MarkClaudeRefusalPayload(c, claudeAccountPlatform(account), dataLineBytes, usage)
		if eventName == "" {
			eventName = eventType
		}
		eventChanged := false

		// 兼容 Kimi cached_tokens → cache_read_input_tokens
		if eventType == "message_start" {
			if msg, ok := event["message"].(map[string]any); ok {
				if u, ok := msg["usage"].(map[string]any); ok {
					eventChanged = reconcileCachedTokens(u) || eventChanged
				}
			}
		}
		if eventType == "message_delta" {
			if u, ok := event["usage"].(map[string]any); ok {
				eventChanged = reconcileCachedTokens(u) || eventChanged
			}
		}

		// Cache TTL Override: 重写 SSE 事件中的 cache_creation 分类。
		// 账号级设置优先；全局 1h 请求注入开启时，默认把 usage 计费归回 5m。
		if overrideTarget, ok := s.resolveCacheTTLUsageOverrideTarget(ctx, account); ok {
			if eventType == "message_start" {
				if msg, ok := event["message"].(map[string]any); ok {
					if u, ok := msg["usage"].(map[string]any); ok {
						eventChanged = rewriteCacheCreationJSON(u, overrideTarget) || eventChanged
					}
				}
			}
			if eventType == "message_delta" {
				if u, ok := event["usage"].(map[string]any); ok {
					eventChanged = rewriteCacheCreationJSON(u, overrideTarget) || eventChanged
				}
			}
		}

		if needModelReplace {
			if msg, ok := event["message"].(map[string]any); ok {
				if model, ok := msg["model"].(string); ok && model == mappedModel {
					msg["model"] = originalModel
					eventChanged = true
				}
			}
		}
		if clientModel != "" && eventType == "message_start" {
			if msg, ok := event["message"].(map[string]any); ok {
				if _, ok := msg["model"].(string); ok {
					msg["model"] = clientModel
					eventChanged = true
				}
			}
		}

		usagePatch := s.extractSSEUsagePatch(event)
		if anthropicStreamEventIsTerminal(eventName, dataLine) {
			status.sawTerminal = true
		}
		if !eventChanged {
			block := ""
			if eventName != "" {
				block = "event: " + eventName + "\n"
			}
			block += "data: " + dataLine + "\n\n"
			output, guardErr := toolMarkupGuard.filter(event, []string{block})
			return output, dataLine, holdTerminal, usagePatch, guardErr
		}

		newData, err := json.Marshal(event)
		if err != nil {
			// 序列化失败，直接透传原始数据
			block := ""
			if eventName != "" {
				block = "event: " + eventName + "\n"
			}
			block += "data: " + dataLine + "\n\n"
			output, guardErr := toolMarkupGuard.filter(event, []string{block})
			return output, dataLine, holdTerminal, usagePatch, guardErr
		}

		block := ""
		if eventName != "" {
			block = "event: " + eventName + "\n"
		}
		block += "data: " + string(newData) + "\n\n"
		output, guardErr := toolMarkupGuard.filter(event, []string{block})
		return output, string(newData), holdTerminal, usagePatch, guardErr
	}

	clientGone := func(cause error) (*streamingResult, error) {
		logger.LegacyPrintf("service.gateway", "Client disconnected; stopping upstream stream: account=%d observed_input=%d observed_output=%d", account.ID, usage.InputTokens, usage.OutputTokens)
		result := &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: true}
		return result, fmt.Errorf("stream usage incomplete: client disconnected: %w", cause)
	}
	flushToolCarry := func() error {
		if toolNameRestorer == nil || !c.Writer.Written() || status.clientDisconnected || c.Request.Context().Err() != nil || ctx.Err() != nil {
			return nil
		}
		for _, data := range toolNameRestorer.flush() {
			block := "event: content_block_delta\ndata: " + string(data) + "\n\n"
			if _, err := io.WriteString(w, reverseToolNamesIfPresentString(c, block)); err != nil {
				status.clientDisconnected = true
				return err
			}
		}
		if err := FlushGatewayResponse(w); err != nil {
			status.clientDisconnected = true
			return err
		}
		return nil
	}
	consumePending := func() error {
		if len(pendingEventLines) == 0 {
			return nil
		}
		outputBlocks, data, hold, usagePatch, err := processSSEEvent(pendingEventLines)
		pendingEventLines = pendingEventLines[:0]
		pendingBytes = 0
		if usagePatch != nil {
			mergeSSEUsagePatch(usage, usagePatch)
		}
		if err != nil {
			if flushErr := flushToolCarry(); flushErr != nil {
				return flushErr
			}
			var sseErr *sseStreamErrorEventError
			isSemanticError := errors.As(err, &sseErr)
			safetyRejected := isSemanticError && isAnthropicStructuredSafetyRejection([]byte(sseErr.RawData))
			if !isSemanticError || safetyRejected || c.Writer.Written() || usage.hasObservedTokens() || claudeToolRecoveryResent(c) {
				message := "upstream stream protocol failure"
				kind := "stream_protocol_error"
				if errors.Is(err, errAnthropicToolCallMarkupAsText) {
					kind = anthropicToolMarkupErrorType
					message = anthropicToolMarkupErrorMessage
					MarkOpsStreamFailure(c, kind, kind, message, http.StatusBadGateway)
				}
				if sseErr != nil {
					// 上游习惯把余额、号池状态甚至内部地址写进 event:error 的 message，
					// 这条路径是原样转发的，必须在这里换成客户可读的通用文案。
					kind, message = status.upstreamErrType, status.upstreamErrMessage
				}
				MarkOpsStreamError(c, kind, message, http.StatusBadGateway)
				kind, message = clientFacingUpstreamErrorPayload(kind, message, status.upstreamErrPayload)
				MarkResponseCommitted(c)
				if deliveryErr := sendErrorEvent(kind, message); deliveryErr != nil {
					status.clientDisconnected = true
					// The caller still needs the semantic error for safety policy
					// classification, even when its notification could not be delivered.
					return errors.Join(err, deliveryErr)
				}
			}
			return err
		}
		if data != "" {
			if firstTokenMs == nil && (status.sawMessageStart || status.semanticContent) {
				ms := int(time.Since(startTime).Milliseconds())
				firstTokenMs = &ms
			}
		}
		for _, block := range restoreToolNameSSEBlocks(toolNameRestorer, outputBlocks) {
			if hold {
				if len(block) > 2*maxLineSize-terminalFrames.Len() {
					return errAnthropicSSEFrameTooLarge
				}
				_, _ = terminalFrames.WriteString(block)
				continue
			}
			prepareHeaders()
			if _, err := io.WriteString(w, reverseToolNamesIfPresentString(c, block)); err != nil {
				status.clientDisconnected = true
				return err
			}
			if err := FlushGatewayResponse(w); err != nil {
				status.clientDisconnected = true
				return err
			}
			lastDataAt = time.Now()
			resetKeepaliveTimer()
		}
		return nil
	}
	clientCtx := c.Request.Context()
	for {
		// Give cancellation priority over a busy stream or a timeout tick.
		if err := clientCtx.Err(); err != nil {
			return clientGone(err)
		}
		if err := ctx.Err(); err != nil {
			return clientGone(err)
		}
		select {
		case <-clientCtx.Done():
			return clientGone(clientCtx.Err())
		case <-ctx.Done():
			return clientGone(ctx.Err())
		case ev, ok := <-events:
			if err := clientCtx.Err(); err != nil {
				return clientGone(err)
			}
			if err := ctx.Err(); err != nil {
				return clientGone(err)
			}
			if !ok {
				if err := consumePending(); err != nil {
					if status.clientDisconnected {
						return clientGone(err)
					}
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, err
				}
				if err := flushToolCarry(); err != nil {
					return clientGone(err)
				}
				status.readErr = io.EOF
				if failure := status.failure(); failure != nil {
					// An empty stream leaves no client message or measured usage to preserve.
					if failure.errType == "stream_incomplete" && !c.Writer.Written() && !sawUpstreamLine && !usage.hasObservedTokens() && !claudeToolRecoveryResent(c) {
						appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
							ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
							Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
							UpstreamStatusCode: http.StatusBadGateway, UpstreamRequestID: resp.Header.Get("x-request-id"),
							Kind: "failover", Message: failure.message,
						})
						return nil, &UpstreamFailoverError{
							StatusCode:   http.StatusBadGateway,
							ResponseBody: []byte(`{"type":"error","error":{"type":"stream_incomplete","message":"upstream stream ended without a terminal event"}}`),
						}
					}
					MarkOpsStreamError(c, failure.errType, failure.message, http.StatusBadGateway)
					MarkResponseCommitted(c)
					if err := sendErrorEvent(failure.errType, failure.message); err != nil {
						return clientGone(err)
					}
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, failure.err
				}
				prepareHeaders()
				if _, err := io.WriteString(w, reverseToolNamesIfPresentString(c, terminalFrames.String())); err != nil {
					return clientGone(err)
				}
				if err := FlushGatewayResponse(w); err != nil {
					return clientGone(err)
				}
				return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, nil
			}
			if ev.err != nil {
				// 检测 context 取消（客户端断开会导致 context 取消，进而影响上游读取）
				if errors.Is(ev.err, context.Canceled) || errors.Is(ev.err, context.DeadlineExceeded) {
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: true}, fmt.Errorf("stream usage incomplete: %w", ev.err)
				}
				// 客户端未断开，正常的错误处理
				if errors.Is(ev.err, bufio.ErrTooLong) {
					logger.LegacyPrintf("service.gateway", "SSE line too long: account=%d max_size=%d error=%v", account.ID, maxLineSize, ev.err)
					if err := sendErrorEvent("response_too_large", fmt.Sprintf("upstream SSE line exceeded %d bytes", maxLineSize)); err != nil {
						return clientGone(err)
					}
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, ev.err
				}
				// 上游中途读错误（unexpected EOF / connection reset 等，常见于 HTTP/2 GOAWAY）：
				// 若尚未向客户端写过任何字节，包成 UpstreamFailoverError 让 handler 层走 failover/重试。
				// 已经开始写流时 SSE 协议无 resume，只能透传错误事件给客户端。
				// 注意:面向客户端的 disconnectMsg 必须用 sanitizeStreamError 剥离地址,
				// 默认 *net.OpError 的 Error() 会泄露内部 IP/端口和上游地址。完整 ev.err
				// 仅在下方 LegacyPrintf 内部日志中保留供运维诊断。
				disconnectMsg := "upstream stream disconnected: " + sanitizeStreamError(ev.err)
				if !c.Writer.Written() && !usage.hasObservedTokens() && !claudeToolRecoveryResent(c) {
					logger.LegacyPrintf("service.gateway", "Upstream stream read error before any client output (account=%d), failing over: %v", account.ID, ev.err)
					body, _ := json.Marshal(map[string]any{
						"type": "error",
						"error": map[string]string{
							"type":    "upstream_disconnected",
							"message": disconnectMsg,
						},
					})
					failoverErr := &UpstreamFailoverError{
						StatusCode:             http.StatusBadGateway,
						ResponseBody:           body,
						RetryableOnSameAccount: true,
					}
					if usesOpenAIOAuthRetryAffinity(account) && classifyUpstreamTransportError(ev.err) == upstreamTransportTransient {
						failoverErr.preserveOpenAIOAuthBinding()
					}
					return nil, failoverErr
				}
				if err := flushToolCarry(); err != nil {
					return clientGone(err)
				}
				if claudeToolRecoveryResent(c) {
					MarkResponseCommitted(c)
				}
				if err := sendErrorEvent("stream_read_error", disconnectMsg); err != nil {
					return clientGone(err)
				}
				return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, fmt.Errorf("stream read error: %w", ev.err)
			}
			sawUpstreamLine = true
			line := ev.line
			if line == "" {
				if err := consumePending(); err != nil {
					if status.clientDisconnected {
						return clientGone(err)
					}
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, err
				}
				continue
			}
			if len(line)+1 > maxLineSize-pendingBytes {
				if err := sendErrorEvent("response_too_large", "upstream SSE frame exceeds size limit"); err != nil {
					return clientGone(err)
				}
				return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, errAnthropicSSEFrameTooLarge
			}
			pendingBytes += len(line) + 1
			pendingEventLines = append(pendingEventLines, line)

		case <-intervalCh:
			lastRead := time.Unix(0, atomic.LoadInt64(&lastReadAt))
			if time.Since(lastRead) < streamInterval {
				continue
			}
			logger.LegacyPrintf("service.gateway", "Stream data interval timeout: account=%d model=%s interval=%s", account.ID, originalModel, streamInterval)
			// 处理流超时，可能标记账户为临时不可调度或错误状态
			if s.rateLimitService != nil {
				s.rateLimitService.HandleStreamTimeout(ctx, account, originalModel)
			}
			if err := sendErrorEvent("stream_timeout", fmt.Sprintf("upstream stream idle for %s", streamInterval)); err != nil {
				return clientGone(err)
			}
			return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, fmt.Errorf("stream data interval timeout")

		case <-keepaliveCh:
			if time.Since(lastDataAt) < keepaliveInterval {
				resetKeepaliveTimer()
				continue
			}
			keepaliveBlock := "event: ping\ndata: {\"type\": \"ping\"}\n\n"
			// A held block may never reach the client. Keep the connection alive
			// without emitting a delta for an unpublished or rejected block.
			if !toolMarkupGuard.holding() && useNoopDeltaKeepalive && noopDeltaKeepaliveBlockIndex >= 0 {
				if block, ok := buildClaudeCodeNoopDeltaKeepalive(noopDeltaKeepaliveBlockIndex, noopDeltaKeepaliveDeltaType); ok {
					keepaliveBlock = block
				}
			}
			prepareHeaders()
			if _, werr := fmt.Fprint(w, keepaliveBlock); werr != nil {
				return clientGone(werr)
			}
			if err := FlushGatewayResponse(w); err != nil {
				return clientGone(err)
			}
			lastDataAt = time.Now()
			resetKeepaliveTimer()
		}
	}

}

func (s *GatewayService) parseSSEUsage(data string, usage *ClaudeUsage) {
	if usage == nil {
		return
	}

	var event map[string]any
	if err := json.Unmarshal([]byte(data), &event); err != nil {
		return
	}

	if event["type"] == "message_delta" {
		usage.observeCompactionUsage(gjson.Get(data, "usage"))
	}
	if patch := s.extractSSEUsagePatch(event); patch != nil {
		mergeSSEUsagePatch(usage, patch)
	}
}

type sseUsagePatch struct {
	promptTokens             int
	promptCacheMissTokens    *int
	inputTokens              int
	hasInputTokens           bool
	outputTokens             int
	hasOutputTokens          bool
	cacheCreationInputTokens int
	hasCacheCreationInput    bool
	cacheReadInputTokens     int
	hasCacheReadInput        bool
	cacheCreation5mTokens    int
	hasCacheCreation5m       bool
	cacheCreation1hTokens    int
	hasCacheCreation1h       bool
}

func (s *GatewayService) extractSSEUsagePatch(event map[string]any) *sseUsagePatch {
	if len(event) == 0 {
		return nil
	}

	eventType, _ := event["type"].(string)
	switch eventType {
	case "message_start":
		msg, _ := event["message"].(map[string]any)
		usageObj, _ := msg["usage"].(map[string]any)
		if len(usageObj) == 0 {
			return nil
		}

		patch := extractAnthropicPromptPatch(usageObj)
		patch.hasInputTokens = true
		if v, ok := parseSSEUsageInt(usageObj["input_tokens"]); ok {
			patch.inputTokens = v
		}
		if v, ok := parseSSEUsageInt(usageObj["cache_creation_input_tokens"]); ok {
			patch.cacheCreationInputTokens = v
			patch.hasCacheCreationInput = true
		}
		if v, ok := parseSSEUsageInt(usageObj["cache_read_input_tokens"]); ok {
			patch.cacheReadInputTokens = max(v, 0)
			patch.hasCacheReadInput = true
		}
		applyAnthropicCacheReadAliases(patch, usageObj)
		// message_start 可能已带非零 output_tokens；流在 message_delta 前中断时它是
		// 唯一已观测到的输出用量。message_delta 的 output_tokens 是累计值，后续覆盖即可。
		if v, ok := parseSSEUsageInt(usageObj["output_tokens"]); ok && v > 0 {
			patch.outputTokens = v
			patch.hasOutputTokens = true
		}
		if cc, ok := usageObj["cache_creation"].(map[string]any); ok {
			if v, exists := parseSSEUsageInt(cc["ephemeral_5m_input_tokens"]); exists {
				patch.cacheCreation5mTokens = v
				patch.hasCacheCreation5m = true
			}
			if v, exists := parseSSEUsageInt(cc["ephemeral_1h_input_tokens"]); exists {
				patch.cacheCreation1hTokens = v
				patch.hasCacheCreation1h = true
			}
		}
		return patch

	case "message_delta":
		usageObj, _ := event["usage"].(map[string]any)
		if len(usageObj) == 0 {
			return nil
		}

		patch := extractAnthropicPromptPatch(usageObj)
		if v, ok := parseSSEUsageInt(usageObj["input_tokens"]); ok && v > 0 {
			patch.inputTokens = v
			patch.hasInputTokens = true
		}
		if v, ok := parseSSEUsageInt(usageObj["output_tokens"]); ok && v > 0 {
			patch.outputTokens = v
			patch.hasOutputTokens = true
		}
		if v, ok := parseSSEUsageInt(usageObj["cache_creation_input_tokens"]); ok && v >= 0 {
			patch.cacheCreationInputTokens = v
			patch.hasCacheCreationInput = true
		}
		if v, ok := parseSSEUsageInt(usageObj["cache_read_input_tokens"]); ok {
			patch.cacheReadInputTokens = max(v, 0)
			patch.hasCacheReadInput = true
		}
		applyAnthropicCacheReadAliases(patch, usageObj)
		if cc, ok := usageObj["cache_creation"].(map[string]any); ok {
			if v, exists := parseSSEUsageInt(cc["ephemeral_5m_input_tokens"]); exists {
				patch.cacheCreation5mTokens = v
				patch.hasCacheCreation5m = true
			}
			if v, exists := parseSSEUsageInt(cc["ephemeral_1h_input_tokens"]); exists {
				patch.cacheCreation1hTokens = v
				patch.hasCacheCreation1h = true
			}
		}
		return patch
	}

	return nil
}

func extractAnthropicPromptPatch(usageObj map[string]any) *sseUsagePatch {
	patch := &sseUsagePatch{}
	patch.promptTokens, _ = parseSSEUsageInt(usageObj["prompt_tokens"])
	if value, ok := parseSSEUsageInt(usageObj["prompt_cache_miss_tokens"]); ok {
		patch.promptCacheMissTokens = &value
	}
	return patch
}

func applyAnthropicCacheReadAliases(patch *sseUsagePatch, usageObj map[string]any) {
	details, _ := usageObj["prompt_tokens_details"].(map[string]any)
	for _, alias := range []any{usageObj["cached_tokens"], details["cached_tokens"], usageObj["prompt_cache_hit_tokens"]} {
		if patch.cacheReadInputTokens != 0 {
			break
		}
		if value, ok := parseSSEUsageInt(alias); ok {
			patch.cacheReadInputTokens = max(value, 0)
			patch.hasCacheReadInput = true
		}
	}
}

func mergeSSEUsagePatch(usage *ClaudeUsage, patch *sseUsagePatch) {
	if usage == nil || patch == nil {
		return
	}

	if patch.hasInputTokens {
		usage.InputTokens = patch.inputTokens
	}
	if patch.hasCacheCreationInput && (patch.cacheCreationInputTokens > 0 || usage.CacheCreationInputTokens <= 0) {
		usage.CacheCreationInputTokens = patch.cacheCreationInputTokens
		usage.cacheCreationInputTokensPresent = true
		usage.cacheCreationInputTokensFromDetails = false
	}
	if patch.hasCacheReadInput && (patch.cacheReadInputTokens > 0 || usage.CacheReadInputTokens <= 0) {
		usage.CacheReadInputTokens = patch.cacheReadInputTokens
	}
	if patch.hasOutputTokens {
		usage.OutputTokens = patch.outputTokens
	}
	if patch.hasCacheCreation5m {
		usage.CacheCreation5mTokens = patch.cacheCreation5mTokens
	}
	if patch.hasCacheCreation1h {
		usage.CacheCreation1hTokens = patch.cacheCreation1hTokens
	}
	if (!usage.cacheCreationInputTokensPresent || usage.cacheCreationInputTokensFromDetails || usage.CacheCreationInputTokens <= 0) && (patch.hasCacheCreation5m || patch.hasCacheCreation1h) {
		usage.CacheCreationInputTokens = max(usage.CacheCreation5mTokens, 0) + max(usage.CacheCreation1hTokens, 0)
		usage.cacheCreationInputTokensFromDetails = true
	}
	normalizeAnthropicPromptTotal(usage, patch.promptTokens, patch.promptCacheMissTokens)
}

func parseSSEUsageInt(value any) (int, bool) {
	switch v := value.(type) {
	case float64:
		return int(v), true
	case float32:
		return int(v), true
	case int:
		return v, true
	case int64:
		return int(v), true
	case int32:
		return int(v), true
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i), true
		}
		if f, err := v.Float64(); err == nil {
			return int(f), true
		}
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return parsed, true
		}
	}
	return 0, false
}

// applyCacheTTLOverride 将所有 cache creation tokens 归入指定的 TTL 类型。
// target 为 "5m" 或 "1h"。返回 true 表示发生了变更。
func applyCacheTTLOverride(usage *ClaudeUsage, target string) bool {
	total := max(usage.CacheCreationInputTokens, 0)
	if total == 0 {
		total = max(usage.CacheCreation5mTokens, 0) + max(usage.CacheCreation1hTokens, 0)
	}
	switch target {
	case "1h":
		if usage.CacheCreation1hTokens == total && usage.CacheCreation5mTokens == 0 {
			return false // 已经全是 1h
		}
		usage.CacheCreation1hTokens = total
		usage.CacheCreation5mTokens = 0
	default: // "5m"
		if usage.CacheCreation5mTokens == total && usage.CacheCreation1hTokens == 0 {
			return false // 已经全是 5m
		}
		usage.CacheCreation5mTokens = total
		usage.CacheCreation1hTokens = 0
	}
	return true
}

// rewriteCacheCreationJSON 在 JSON usage 对象中重写 cache_creation 嵌套对象的 TTL 分类。
// usageObj 是 usage JSON 对象（map[string]any）。
func rewriteCacheCreationJSON(usageObj map[string]any, target string) bool {
	ccObj, _ := usageObj["cache_creation"].(map[string]any)
	if ccObj == nil {
		return false
	}
	v5m, _ := parseSSEUsageInt(ccObj["ephemeral_5m_input_tokens"])
	v1h, _ := parseSSEUsageInt(ccObj["ephemeral_1h_input_tokens"])
	aggregate, present := parseSSEUsageInt(usageObj["cache_creation_input_tokens"])
	usage := ClaudeUsage{
		CacheCreationInputTokens:        aggregate,
		cacheCreationInputTokensPresent: present,
		CacheCreation5mTokens:           v5m,
		CacheCreation1hTokens:           v1h,
	}
	if !applyCacheTTLOverride(&usage, target) {
		return false
	}
	ccObj["ephemeral_5m_input_tokens"] = float64(usage.CacheCreation5mTokens)
	ccObj["ephemeral_1h_input_tokens"] = float64(usage.CacheCreation1hTokens)
	return true
}

func (s *GatewayService) resolveCacheTTLUsageOverrideTarget(ctx context.Context, account *Account) (string, bool) {
	if account == nil {
		return "", false
	}
	if account.IsCacheTTLOverrideEnabled() {
		return account.GetCacheTTLOverrideTarget(), true
	}
	if account.IsAnthropicOAuthOrSetupToken() && s != nil && s.settingService != nil && s.settingService.IsAnthropicCacheTTL1hInjectionEnabled(ctx) {
		return cacheTTLTarget5m, true
	}
	return "", false
}

func (s *GatewayService) handleNonStreamingResponse(ctx context.Context, resp *http.Response, c *gin.Context, account *Account, originalModel, mappedModel string) (*ClaudeUsage, error) {
	// 更新5h窗口状态
	s.rateLimitService.UpdateSessionWindow(ctx, account, resp.Header)

	body, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, anthropicTooLargeError)
	if err != nil {
		return nil, err
	}
	observer := upstreamResponseModelObserverFromContext(c)
	if observer == nil {
		observer = beginUpstreamResponseModelObservation(c)
	}
	observer.ObserveAnthropic(body)

	// 解析usage
	var response struct {
		Usage ClaudeUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
			return nil, invalidNonStreamingJSONFailoverError(ctx, s.rateLimitService, resp, account, body, err, mappedModel)
		}
		return nil, fmt.Errorf("parse response: %w", err)
	}

	response.Usage.observeAntiDistillationUsage(gjson.GetBytes(body, "usage"))
	response.Usage.antiDistillationCompleted = gjson.GetBytes(body, "type").String() == "message" && gjson.GetBytes(body, "stop_reason").String() != "" && gjson.GetBytes(body, "stop_reason").String() != "refusal"
	response.Usage.antiDistillationInvalid = response.Usage.antiDistillationInvalid || groupProtectionContentHasMedia(gjson.GetBytes(body, "content"))
	mergeRawAnthropicCacheCreationUsage(gjson.GetBytes(body, "usage"), &response.Usage)
	normalizeAnthropicCompatiblePromptUsage(gjson.GetBytes(body, "usage"), &response.Usage)
	MarkClaudeRefusalPayload(c, claudeAccountPlatform(account), body, &response.Usage)

	// 兼容 Kimi cached_tokens → cache_read_input_tokens
	if response.Usage.CacheReadInputTokens == 0 {
		cachedTokens := gjson.GetBytes(body, "usage.cached_tokens").Int()
		if cachedTokens > 0 {
			response.Usage.CacheReadInputTokens = int(cachedTokens)
			if newBody, err := sjson.SetBytes(body, "usage.cache_read_input_tokens", cachedTokens); err == nil {
				body = newBody
			}
		}
	}

	// Cache TTL Override: 重写 non-streaming 响应中的 cache_creation 分类。
	// 账号级设置优先；全局 1h 请求注入开启时，默认把 usage 计费归回 5m。
	if overrideTarget, ok := s.resolveCacheTTLUsageOverrideTarget(ctx, account); ok {
		if changed := applyCacheTTLOverride(&response.Usage, overrideTarget); changed && gjson.GetBytes(body, "usage.cache_creation").IsObject() {
			// 同步更新 body JSON 中的嵌套 cache_creation 对象
			if newBody, err := sjson.SetBytes(body, "usage.cache_creation.ephemeral_5m_input_tokens", response.Usage.CacheCreation5mTokens); err == nil {
				body = newBody
			}
			if newBody, err := sjson.SetBytes(body, "usage.cache_creation.ephemeral_1h_input_tokens", response.Usage.CacheCreation1hTokens); err == nil {
				body = newBody
			}
		}
	}

	if IsForceCacheBilling(ctx) && response.Usage.InputTokens > 0 {
		body, err = classifyAnthropicResponseInputAsCacheRead(body, &response.Usage)
		if err != nil {
			return nil, err
		}
	}

	// 如果有模型映射，替换响应中的model字段
	if originalModel != mappedModel {
		body = s.replaceModelInResponseBody(body, mappedModel, originalModel)
	}
	body = restoreCompositeClientModel(ctx, body)

	responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)

	contentType := "application/json"
	if s.cfg != nil && !s.cfg.Security.ResponseHeaders.Enabled {
		if upstreamType := resp.Header.Get("Content-Type"); upstreamType != "" {
			contentType = upstreamType
		}
	}

	body = reverseToolNamesIfPresent(c, body)

	// 写入响应
	c.Data(resp.StatusCode, contentType, body)

	response.Usage.observeCompactionUsage(gjson.GetBytes(body, "usage"))
	return &response.Usage, nil
}

// replaceModelInResponseBody 替换响应体中的model字段
// 使用 gjson/sjson 精确替换，避免全量 JSON 反序列化
func (s *GatewayService) replaceModelInResponseBody(body []byte, fromModel, toModel string) []byte {
	if m := gjson.GetBytes(body, "model"); m.Exists() && m.Str == fromModel {
		newBody, err := sjson.SetBytes(body, "model", toModel)
		if err != nil {
			return body
		}
		return newBody
	}
	return body
}

// reconcileCachedTokens 兼容 Kimi 等上游：
// 将 OpenAI 风格的 cached_tokens 映射到 Claude 标准的 cache_read_input_tokens
func reconcileCachedTokens(usage map[string]any) bool {
	if usage == nil {
		return false
	}
	cacheRead, _ := usage["cache_read_input_tokens"].(float64)
	if cacheRead > 0 {
		return false // 已有标准字段，无需处理
	}
	cached, _ := usage["cached_tokens"].(float64)
	if cached <= 0 {
		return false
	}
	usage["cache_read_input_tokens"] = cached
	return true
}
