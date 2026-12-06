package service

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type openAICompatSessionResponseBinding struct {
	ResponseID           string
	TurnState            string
	ContinuationDisabled bool
	ExpiresAt            time.Time
}

type openAICompatContinuationRecoveryKey struct{}

func openAICompatContinuationRecoveryTried(ctx context.Context) bool {
	tried, _ := ctx.Value(openAICompatContinuationRecoveryKey{}).(bool)
	return tried
}

func markOpenAICompatContinuationRecoveryTried(ctx context.Context) context.Context {
	return context.WithValue(ctx, openAICompatContinuationRecoveryKey{}, true)
}

func openAICompatContinuationEnabled(account *Account, model string) bool {
	if account == nil || account.Type != AccountTypeAPIKey {
		return false
	}
	return shouldAutoInjectPromptCacheKeyForCompat(model)
}

func trimAnthropicCompatResponsesInputToLatestTurn(req *apicompat.ResponsesRequest) {
	if req == nil || len(req.Input) == 0 {
		return
	}

	var items []apicompat.ResponsesInputItem
	if err := json.Unmarshal(req.Input, &items); err != nil || len(items) == 0 {
		return
	}

	start := latestAnthropicCompatResponsesInputTurnStart(items)
	trimmed := append([]apicompat.ResponsesInputItem(nil), items[start:]...)
	if len(trimmed) == len(items) {
		return
	}
	if input, err := json.Marshal(trimmed); err == nil {
		req.Input = input
	}
}

func latestAnthropicCompatResponsesInputTurnStart(items []apicompat.ResponsesInputItem) int {
	if len(items) == 0 {
		return 0
	}

	start := len(items) - 1
	last := items[start]
	switch {
	case last.Type == "function_call_output":
		for start > 0 && items[start-1].Type == "function_call_output" {
			start--
		}
	case last.Type == "message" && last.Role == "user":
		for start > 0 && items[start-1].Type == "function_call_output" {
			start--
		}
	default:
		return start
	}

	return expandAnthropicCompatResponsesInputToolCallStart(items, start)
}

func expandAnthropicCompatResponsesInputToolCallStart(items []apicompat.ResponsesInputItem, start int) int {
	if start < 0 || start >= len(items) {
		return start
	}

	needed := make(map[string]struct{})
	for i := start; i < len(items); i++ {
		if items[i].Type != "function_call_output" {
			continue
		}
		callID := strings.TrimSpace(items[i].CallID)
		if callID != "" {
			needed[callID] = struct{}{}
		}
	}
	if len(needed) == 0 {
		return start
	}

	expandedStart := start
	for i := start - 1; i >= 0 && len(needed) > 0; i-- {
		if items[i].Type != "function_call" {
			continue
		}
		callID := strings.TrimSpace(items[i].CallID)
		if _, ok := needed[callID]; !ok {
			continue
		}
		delete(needed, callID)
		expandedStart = i
	}
	return expandedStart
}

// Select one error envelope, including JSON encoded in its message. Code and
// message always come from that same envelope; context fields are never scanned.
func openAICompatContinuationError(upstreamMsg string, upstreamBody []byte) (code, message string) {
	body := strings.TrimSpace(string(upstreamBody))
	if body == "" {
		body = strings.TrimSpace(upstreamMsg)
	}
	for depth := 0; depth < 4; depth++ {
		if !gjson.Valid(body) {
			if strings.HasPrefix(body, "{") || strings.HasPrefix(body, "[") {
				return "", ""
			}
			return "", body
		}
		envelope := gjson.Parse(body)
		if envelope.Type == gjson.String {
			body = strings.TrimSpace(envelope.String())
			continue
		}
		if !envelope.IsObject() {
			return "", ""
		}
		if nested := envelope.Get("error"); nested.Exists() {
			if nested.Type == gjson.String {
				// Select only this error string. Encoded envelopes consume the
				// same depth budget and never inherit outer code/context fields.
				body = strings.TrimSpace(nested.String())
				continue
			}
			if !nested.IsObject() {
				return "", ""
			}
			envelope = nested
		}
		codeValue, messageValue := envelope.Get("code"), envelope.Get("message")
		if messageValue.Type == gjson.Null {
			messageValue = envelope.Get("detail")
		}
		if (codeValue.Type != gjson.Null && codeValue.Type != gjson.String) ||
			(messageValue.Type != gjson.Null && messageValue.Type != gjson.String) {
			return "", ""
		}
		code, message = strings.TrimSpace(codeValue.String()), strings.TrimSpace(messageValue.String())
		if !strings.HasPrefix(message, "{") && !strings.HasPrefix(message, "[") {
			return code, message
		}
		body = message
	}
	return "", ""
}

var openAICompatUnsupportedPreviousResponseParameter = regexp.MustCompile(`(?i)(?:^|[.;:!?\r\n]\s*)unsupported parameter:?\s*['"]?previous_response_id['"]?(?:$|[\s.,;:!?])`)
var openAICompatUnsupportedPreviousResponseMessage = regexp.MustCompile(`(?i)(?:^|[.;:!?\r\n]\s*)(?:the )?(?:parameter )?['"]?previous_response_id['"]? (?:is (?:not supported|only supported on responses websocket|not available for this user)|requires an openai api-key account for http requests)(?:$|[\s.,;:!?])`)

func isOpenAICompatPreviousResponseNotFound(statusCode int, upstreamMsg string, upstreamBody []byte) bool {
	if statusCode != http.StatusBadRequest && statusCode != http.StatusNotFound {
		return false
	}
	code, message := openAICompatContinuationError(upstreamMsg, upstreamBody)
	lower := strings.ToLower(message)
	return strings.EqualFold(code, "previous_response_not_found") ||
		strings.Contains(lower, "previous_response_not_found") ||
		lower == "previous_response_id is not available for this user" ||
		previousResponseAnchorLost(lower) ||
		openAICompatUnsupportedPreviousResponseParameter.MatchString(message)
}

// previousResponseAnchorLost 判断上游这句「上一轮 response 我这边没有了」的具体措辞。
// 各家兼容型中转的说法并不统一：codex 原生回 previous_response_not_found，
// vip.mdkj.lol 这类中转回的是 "The previous response is unavailable for continuation.
// Resend the complete conversation context."。只要确认锚点失效，就应该丢弃续接、
// 带完整上下文重试一次，而不是把这个 400 直接抛给客户——排查时见过一个客户端
// 因此连续几个小时每一轮都失败。
func previousResponseAnchorLost(lower string) bool {
	for _, predicate := range []string{
		"not found",
		"is not found",
		"is unavailable",
		"has expired",
		"is expired",
		"is no longer available",
		"cannot be found",
		"does not exist",
		"is missing",
	} {
		// The predicate must describe the response itself, not a model/tool
		// mentioned elsewhere in the sentence. Require a complete clause so
		// "previous response is missing a tool definition" is not anchor loss.
		_, suffix, found := strings.Cut(lower, "previous response "+predicate)
		if !found {
			continue
		}
		if suffix == "" || strings.ContainsAny(suffix[:1], ".,;:!?\r\n") {
			return true
		}
		if predicate == "is unavailable" && (suffix == " for continuation" || strings.HasPrefix(suffix, " for continuation.")) {
			return true
		}
	}
	return false
}

func isOpenAICompatPreviousResponseUnsupported(statusCode int, upstreamMsg string, upstreamBody []byte) bool {
	if statusCode != http.StatusBadRequest {
		return false
	}
	_, message := openAICompatContinuationError(upstreamMsg, upstreamBody)
	return openAICompatUnsupportedPreviousResponseParameter.MatchString(message) ||
		openAICompatUnsupportedPreviousResponseMessage.MatchString(message)
}

func openAICompatSessionResponseKey(c *gin.Context, account *Account, promptCacheKey string) string {
	key := strings.TrimSpace(promptCacheKey)
	if account == nil || key == "" {
		return ""
	}
	apiKeyID := int64(0)
	if c != nil {
		apiKeyID = getAPIKeyIDFromContext(c)
	}
	return strings.Join([]string{
		strconv.FormatInt(account.ID, 10),
		strconv.FormatInt(apiKeyID, 10),
		key,
	}, "\x00")
}

func (s *OpenAIGatewayService) getOpenAICompatSessionResponseID(_ context.Context, c *gin.Context, account *Account, promptCacheKey string) string {
	if s == nil {
		return ""
	}
	key := openAICompatSessionResponseKey(c, account, promptCacheKey)
	if key == "" {
		return ""
	}
	raw, ok := s.openaiCompatSessionResponses.Load(key)
	if !ok {
		return ""
	}
	binding, ok := raw.(openAICompatSessionResponseBinding)
	if !ok {
		s.openaiCompatSessionResponses.Delete(key)
		return ""
	}
	if !binding.ExpiresAt.IsZero() && time.Now().After(binding.ExpiresAt) {
		s.openaiCompatSessionResponses.Delete(key)
		return ""
	}
	if binding.ContinuationDisabled {
		return ""
	}
	if strings.TrimSpace(binding.ResponseID) == "" {
		s.openaiCompatSessionResponses.Delete(key)
		return ""
	}
	return strings.TrimSpace(binding.ResponseID)
}

func (s *OpenAIGatewayService) bindOpenAICompatSessionResponseID(_ context.Context, c *gin.Context, account *Account, promptCacheKey, responseID string) {
	if s == nil {
		return
	}
	key := openAICompatSessionResponseKey(c, account, promptCacheKey)
	id := strings.TrimSpace(responseID)
	if key == "" || id == "" {
		return
	}
	binding := openAICompatSessionResponseBinding{
		ResponseID: id,
		ExpiresAt:  time.Now().Add(s.openAIWSResponseStickyTTL()),
	}
	if raw, ok := s.openaiCompatSessionResponses.Load(key); ok {
		if existing, ok := raw.(openAICompatSessionResponseBinding); ok {
			if existing.ContinuationDisabled {
				existing.ResponseID = ""
				existing.ExpiresAt = time.Now().Add(s.openAIWSResponseStickyTTL())
				s.openaiCompatSessionResponses.Store(key, existing)
				return
			}
			binding.TurnState = existing.TurnState
		}
	}
	s.openaiCompatSessionResponses.Store(key, binding)
}

func (s *OpenAIGatewayService) deleteOpenAICompatSessionResponseID(_ context.Context, c *gin.Context, account *Account, promptCacheKey string) {
	if s == nil {
		return
	}
	key := openAICompatSessionResponseKey(c, account, promptCacheKey)
	if key == "" {
		return
	}
	raw, ok := s.openaiCompatSessionResponses.Load(key)
	if !ok {
		return
	}
	binding, ok := raw.(openAICompatSessionResponseBinding)
	if !ok {
		s.openaiCompatSessionResponses.Delete(key)
		return
	}
	binding.ResponseID = ""
	if strings.TrimSpace(binding.TurnState) == "" && !binding.ContinuationDisabled {
		s.openaiCompatSessionResponses.Delete(key)
		return
	}
	binding.ExpiresAt = time.Now().Add(s.openAIWSResponseStickyTTL())
	s.openaiCompatSessionResponses.Store(key, binding)
}

func (s *OpenAIGatewayService) disableOpenAICompatSessionContinuation(_ context.Context, c *gin.Context, account *Account, promptCacheKey string) {
	if s == nil {
		return
	}
	key := openAICompatSessionResponseKey(c, account, promptCacheKey)
	if key == "" {
		return
	}
	binding := openAICompatSessionResponseBinding{
		ContinuationDisabled: true,
		ExpiresAt:            time.Now().Add(s.openAIWSResponseStickyTTL()),
	}
	if raw, ok := s.openaiCompatSessionResponses.Load(key); ok {
		if existing, ok := raw.(openAICompatSessionResponseBinding); ok {
			binding.TurnState = existing.TurnState
		}
	}
	s.openaiCompatSessionResponses.Store(key, binding)
}

func (s *OpenAIGatewayService) isOpenAICompatSessionContinuationDisabled(_ context.Context, c *gin.Context, account *Account, promptCacheKey string) bool {
	if s == nil {
		return false
	}
	key := openAICompatSessionResponseKey(c, account, promptCacheKey)
	if key == "" {
		return false
	}
	raw, ok := s.openaiCompatSessionResponses.Load(key)
	if !ok {
		return false
	}
	binding, ok := raw.(openAICompatSessionResponseBinding)
	if !ok {
		s.openaiCompatSessionResponses.Delete(key)
		return false
	}
	if !binding.ExpiresAt.IsZero() && time.Now().After(binding.ExpiresAt) {
		s.openaiCompatSessionResponses.Delete(key)
		return false
	}
	return binding.ContinuationDisabled
}

func (s *OpenAIGatewayService) getOpenAICompatSessionTurnState(_ context.Context, c *gin.Context, account *Account, promptCacheKey string) string {
	if s == nil {
		return ""
	}
	key := openAICompatSessionResponseKey(c, account, promptCacheKey)
	if key == "" {
		return ""
	}
	raw, ok := s.openaiCompatSessionResponses.Load(key)
	if !ok {
		return ""
	}
	binding, ok := raw.(openAICompatSessionResponseBinding)
	if !ok || strings.TrimSpace(binding.TurnState) == "" {
		return ""
	}
	if !binding.ExpiresAt.IsZero() && time.Now().After(binding.ExpiresAt) {
		s.openaiCompatSessionResponses.Delete(key)
		return ""
	}
	return strings.TrimSpace(binding.TurnState)
}

func (s *OpenAIGatewayService) bindOpenAICompatSessionTurnState(_ context.Context, c *gin.Context, account *Account, promptCacheKey, turnState string) {
	if s == nil {
		return
	}
	key := openAICompatSessionResponseKey(c, account, promptCacheKey)
	state := strings.TrimSpace(turnState)
	if key == "" || state == "" {
		return
	}
	binding := openAICompatSessionResponseBinding{
		TurnState: state,
		ExpiresAt: time.Now().Add(s.openAIWSResponseStickyTTL()),
	}
	if raw, ok := s.openaiCompatSessionResponses.Load(key); ok {
		if existing, ok := raw.(openAICompatSessionResponseBinding); ok {
			binding.ResponseID = existing.ResponseID
			binding.ContinuationDisabled = existing.ContinuationDisabled
		}
	}
	s.openaiCompatSessionResponses.Store(key, binding)
}
