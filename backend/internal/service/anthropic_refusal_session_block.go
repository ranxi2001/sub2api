package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Anthropic 上游在会话被拒答/降级后会封禁该会话：后续同会话请求一律
// 403「This session is blocked after a refusal or fallback; start a new
// session to continue」。旧 session 的客户端重试每次都打到上游（可能
// 产生上游费用），且 403 会走重试/failover 并计入账号错误、把账号打
// 熔断——但这不是账号健康问题，是会话级确定性拒绝。
//
// 本文件把该错误纳入与 cyber session block 同一套会话屏蔽：复用
// cyber_session_block_enabled 开关与 TTL、同一 CyberSessionBlockStore
// 存储；首次命中记录屏蔽并直接返回清晰错误（不重试、不 failover、
// 不计账号错误），后续同会话请求在 handler 准入阶段本地拒绝，不再
// 打上游。屏蔽键命名空间与 cyber 分开，避免跨协议误伤。
const anthropicRefusalSessionBlockedPhrase = "session is blocked after a refusal"

// ErrAnthropicRefusalSessionBlocked 表示上游已封禁该会话且响应已写出。
// handler 据此终止请求（不 failover、不计费）。
var ErrAnthropicRefusalSessionBlocked = errors.New("anthropic session blocked after refusal; start a new session")

const anthropicRefusalSessionBlockedClientMsg = "This session is blocked after a refusal or fallback; start a new session to continue. 该会话已被上游屏蔽，请开启新会话。"

// IsAnthropicRefusalSessionBlocked 判断上游响应是否为会话拒答封禁。
func IsAnthropicRefusalSessionBlocked(statusCode int, body []byte) bool {
	if statusCode != http.StatusForbidden || len(body) == 0 {
		return false
	}
	return strings.Contains(strings.ToLower(string(body)), anthropicRefusalSessionBlockedPhrase)
}

// anthropicSessionIdentity 提取 Anthropic 请求的稳定会话身份。
// 优先级：显式 session/thread header 与 client_metadata（复用 cyber 的
// 解析）→ X-Claude-Code-Session-Id → metadata.user_id 中的 session 段
// （Claude Code 格式 user_<device>_account_<uuid>_session_<uuid>，或
// JSON 形式的 session_id 字段）。
//
// 不使用 metadata.user_id 整体：它含设备/账号标识，用整体会把同一
// 用户的其他会话一起屏蔽。无任何会话身份时返回空，调用方回退到
// 请求内容指纹（只挡完全相同的重试，不误伤新会话）。
func anthropicSessionIdentity(c *gin.Context, body []byte) (kind, value string) {
	if resolution := resolveOpenAIClientSessionIdentity(c, body); resolution.metadata.Status == OpenAIClientSessionIdentityResolved {
		return resolution.identity.kind, resolution.identity.value
	}
	return claudeSessionIdentity(c, body)
}

func claudeSessionIdentity(c *gin.Context, body []byte) (kind, value string) {
	if sessionID := ClaudeCodeSessionIDFromHeader(c); sessionID != "" {
		return openAIClientSessionKindSession, sessionID
	}
	if len(body) > 0 {
		if userID := gjson.GetBytes(body, "metadata.user_id").String(); userID != "" {
			if parsed := ParseMetadataUserID(userID); parsed != nil && parsed.SessionID != "" {
				if sessionID := sanitizeSessionID(parsed.SessionID); sessionID != "" {
					return openAIClientSessionKindSession, sessionID
				}
			}
		}
	}
	return "", ""
}

func anthropicRefusalBlockKey(apiKeyID int64, kind, value string) string {
	raw := "anthropic-refusal-session:v1|api_key=" + strconv.FormatInt(apiKeyID, 10) + "|kind=" + kind + "|id=" + value
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func anthropicRefusalFingerprintKey(apiKeyID int64, body []byte) string {
	if apiKeyID <= 0 || len(body) == 0 {
		return ""
	}
	digest := sha256.New()
	_, _ = io.WriteString(digest, "anthropic-refusal-fingerprint:v2|api_key="+strconv.FormatInt(apiKeyID, 10)+"|")
	_, _ = digest.Write(body)
	return hex.EncodeToString(digest.Sum(nil))
}

type anthropicRefusalSession struct {
	apiKeyID int64
	keys     []string
}

const anthropicRefusalSessionContextKey = "anthropic_refusal_session"

func (s *GatewayService) BindAnthropicRefusalSession(ctx context.Context, c *gin.Context, body []byte) {
	if c == nil {
		return
	}
	if _, bound := c.Get(anthropicRefusalSessionContextKey); bound {
		return
	}
	if enabled, _ := s.refusalSessionBlockRuntime(ctx); !enabled {
		return
	}
	apiKeyID := getAPIKeyIDFromContext(c)
	c.Set(anthropicRefusalSessionContextKey, anthropicRefusalSession{
		apiKeyID: apiKeyID,
		keys:     anthropicRefusalBlockKeys(apiKeyID, c, body),
	})
}

func anthropicRefusalBlockKeys(apiKeyID int64, c *gin.Context, body []byte) []string {
	if apiKeyID <= 0 {
		return nil
	}
	if c != nil {
		value, _ := c.Get(anthropicRefusalSessionContextKey)
		if session, ok := value.(anthropicRefusalSession); ok && session.apiKeyID == apiKeyID {
			return session.keys
		}
	}
	if kind, value := anthropicSessionIdentity(c, body); value != "" {
		return []string{anthropicRefusalBlockKey(apiKeyID, kind, value)}
	}
	if key := anthropicRefusalFingerprintKey(apiKeyID, body); key != "" {
		return []string{key}
	}
	return nil
}

func (s *GatewayService) refusalSessionBlockStore() CyberSessionBlockStore {
	if s == nil || s.cache == nil {
		return nil
	}
	store, ok := s.cache.(CyberSessionBlockStore)
	if !ok {
		return nil
	}
	return store
}

func (s *GatewayService) refusalSessionBlockRuntime(ctx context.Context) (bool, time.Duration) {
	if s == nil || s.settingService == nil || s.settingService.settingRepo == nil {
		return false, time.Hour
	}
	return s.settingService.GetCyberSessionBlockRuntime(ctx)
}

func (s *GatewayService) anthropicRefusalLogOnly(ctx context.Context, c *gin.Context) bool {
	if c == nil || s == nil || s.settingService == nil || s.settingService.settingRepo == nil {
		return false
	}
	apiKey := getAPIKeyFromContext(c)
	return apiKey != nil && s.settingService.IsCyberPolicyUserAllowlisted(ctx, apiKey.UserID)
}

// FindAnthropicRefusalSessionBlocked 在准入阶段检查会话是否已被屏蔽。
// 开关关闭、存储不可用或查询失败时 fail-open 返回 ""。
func (s *GatewayService) FindAnthropicRefusalSessionBlocked(ctx context.Context, apiKeyID int64, c *gin.Context, body []byte) string {
	enabled, _ := s.refusalSessionBlockRuntime(ctx)
	if !enabled || s.anthropicRefusalLogOnly(ctx, c) {
		return ""
	}
	keys := anthropicRefusalBlockKeys(apiKeyID, c, body)
	if len(keys) == 0 {
		return ""
	}
	store := s.refusalSessionBlockStore()
	if store == nil {
		return ""
	}
	matched, err := store.FindCyberSessionBlocked(ctx, keys)
	if err != nil {
		logger.LegacyPrintf("service.gateway", "anthropic refusal session block read failed: err=%v", err)
		return ""
	}
	return matched
}

// MarkAnthropicRefusalSessionBlocked 记录会话屏蔽（TTL 用 cyber setting）。
func (s *GatewayService) MarkAnthropicRefusalSessionBlocked(ctx context.Context, apiKeyID int64, c *gin.Context, body []byte) {
	enabled, ttl := s.refusalSessionBlockRuntime(ctx)
	if !enabled || s.anthropicRefusalLogOnly(ctx, c) {
		return
	}
	keys := anthropicRefusalBlockKeys(apiKeyID, c, body)
	if len(keys) == 0 {
		return
	}
	store := s.refusalSessionBlockStore()
	if store == nil {
		return
	}
	blockCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := store.SetCyberSessionBlocked(blockCtx, "", keys, ttl); err != nil {
		logger.LegacyPrintf("service.gateway", "anthropic refusal session block write failed: err=%v", err)
	}
}

// WriteAnthropicRefusalSessionBlocked 写出本地拒绝响应（准入阶段命中时）。
func WriteAnthropicRefusalSessionBlocked(c *gin.Context) {
	if c == nil {
		return
	}
	MarkOpsRequestScopedError(c, "permission_error")
	MarkResponseCommitted(c)
	payload := gin.H{"type": "error", "error": gin.H{
		"type":    "permission_error",
		"code":    "session_blocked_after_refusal",
		"message": anthropicRefusalSessionBlockedClientMsg,
	}}
	if gatewaySSEStarted(c) {
		MarkOpsStreamErrorValue(c, OpsStreamError{
			ErrType: "permission_error", Code: "session_blocked_after_refusal",
			Message: anthropicRefusalSessionBlockedClientMsg, IntendedStatus: http.StatusForbidden,
			UpstreamStatus: http.StatusForbidden, RequestScoped: true,
		})
		c.SSEvent("error", payload)
		c.Writer.Flush()
		return
	}
	c.JSON(http.StatusForbidden, payload)
}

// interceptAnthropicRefusalSessionBlocked 在上游响应进入重试/failover
// 策略前拦截会话封禁 403：记录屏蔽、写出清晰错误、返回 true 使调用方
// 以 ErrAnthropicRefusalSessionBlocked 终止（不重试、不换号、不计账号
// 错误）。开关关闭时不拦截，保持原有 403 处理路径。
func (s *GatewayService) interceptAnthropicRefusalSessionBlocked(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, requestBody []byte) bool {
	if account == nil || account.Platform != PlatformAnthropic || resp == nil || resp.Body == nil ||
		resp.StatusCode != http.StatusForbidden {
		return false
	}
	enabled, _ := s.refusalSessionBlockRuntime(ctx)
	if !enabled {
		return false
	}
	body, complete := peekAnthropicForbiddenBody(resp)
	if !complete || !IsAnthropicRefusalSessionBlocked(resp.StatusCode, body) {
		return false
	}
	s.rejectAnthropicRefusalSession(ctx, c, account, resp, requestBody)
	return true
}

const anthropicForbiddenBodyLimit = 64 * 1024

// A bounded prefix is sufficient for redaction, never for replay. Keep the entity and
// closer for payload passthrough if the response is not intercepted.
func peekAnthropicForbiddenBody(resp *http.Response) ([]byte, bool) {
	original := resp.Body
	body, err := io.ReadAll(io.LimitReader(original, anthropicForbiddenBodyLimit+1))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), original), original}
	return body, err == nil && len(body) <= anthropicForbiddenBodyLimit
}

func (s *GatewayService) rejectAnthropicRefusalSession(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, requestBody []byte) {
	_ = resp.Body.Close()
	s.MarkAnthropicRefusalSessionBlocked(ctx, getAPIKeyIDFromContext(c), c, requestBody)
	setOpsUpstreamError(c, resp.StatusCode, anthropicRefusalSessionBlockedClientMsg, "")
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: resp.StatusCode,
		UpstreamRequestID:  resp.Header.Get("x-request-id"),
		Kind:               "session_blocked_after_refusal",
		Message:            anthropicRefusalSessionBlockedClientMsg,
	})
	WriteAnthropicRefusalSessionBlocked(c)
}
