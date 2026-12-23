package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// ForwardAsChatCompletions accepts an OpenAI Chat Completions API request body,
// converts it to Anthropic Messages format (chained via Responses format),
// forwards to the Anthropic upstream, and converts the response back to Chat
// Completions format. This enables Chat Completions clients to access Anthropic
// models through Anthropic platform groups.
func (s *GatewayService) ForwardAsChatCompletions(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	parsed *ParsedRequest,
) (*ForwardResult, error) {
	if !accountAllowedByAPIKeyGroup(ctx, account) {
		return nil, ErrAPIKeyPrimaryGroupRequired
	}
	if account = account.withUpstreamRoute(ctx, APIProtocolChatCompletions, gjson.GetBytes(body, "model").String(), false); account.usesAnthropicUpstreamBridge() {
		return s.forwardAnthropicCompatible(ctx, c, account, body, APIProtocolChatCompletions)
	}
	if err := CheckUpstreamModeration(ctx, c, account); err != nil {
		return nil, err
	}

	body = filterDeepSeekRequest(body, account)
	startTime := time.Now()
	if err := rejectGeminiAccountOnAnthropicChain(account); err != nil {
		return nil, err
	}

	// 1. Parse Chat Completions request
	var ccReq apicompat.ChatCompletionsRequest
	if err := json.Unmarshal(body, &ccReq); err != nil {
		return nil, fmt.Errorf("parse chat completions request: %w", err)
	}
	originalModel := ccReq.Model
	clientStream := ccReq.Stream
	if err := apicompat.ValidateChatCompletionsAnthropicMedia(&ccReq); err != nil {
		writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}

	// 2. Resolve the final upstream model before model-specific conversion.
	mappedModel := originalModel
	if account.Type == AccountTypeAPIKey || account.Type == AccountTypeServiceAccount {
		mappedModel = account.GetMappedModel(originalModel)
	}
	if mappedModel == originalModel && account.Platform == PlatformAnthropic && account.Type == AccountTypeServiceAccount {
		normalized := normalizeVertexAnthropicModelID(claude.NormalizeModelID(originalModel))
		if normalized != originalModel {
			mappedModel = normalized
		}
	} else if mappedModel == originalModel && account.Platform == PlatformAnthropic && account.Type != AccountTypeAPIKey {
		normalized := claude.NormalizeModelID(originalModel)
		if normalized != originalModel {
			mappedModel = normalized
		}
	}

	// Convert CC → Responses → Anthropic (chained conversion).
	// Claude refuses (reasoning_extraction) when earlier turns show reasoning as
	// visible text, so it is dropped here; other upstreams still get it back.
	if rejectsVisibleHistoryReasoning(mappedModel) {
		dropChatHistoryReasoning(ccReq.Messages)
	}
	responsesReq, err := apicompat.ChatCompletionsToResponsesForAnthropicWithReplay(&ccReq, chatReplaysAnthropicThinking(mappedModel))
	if err != nil {
		writeChatInputAudioValidationError(c, err)
		return nil, fmt.Errorf("convert chat completions to responses: %w", err)
	}
	if err := apicompat.PreserveChatCompletionsAnthropicToolMedia(&ccReq, responsesReq); err != nil {
		writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "Failed to convert tool media")
		return nil, err
	}
	if err := validateClaude55Request(body, mappedModel); err != nil {
		writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}
	responsesReq.Model = mappedModel
	anthropicReq, err := apicompat.ResponsesToAnthropicRequestWithOptions(responsesReq, apicompat.ResponsesToAnthropicOptions{StrictMedia: true, NativeTarget: true})
	if err != nil {
		var mediaErr *apicompat.AnthropicMediaError
		if errors.As(err, &mediaErr) || isClaude55SignedThinkingModel(mappedModel) {
			writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		}
		return nil, fmt.Errorf("convert responses to anthropic: %w", err)
	}

	// 3. Force upstream streaming
	anthropicReq.Stream = true
	reqStream := true

	// 4. Enable top-level automatic prompt caching for Claude API-key upstreams
	applyChatCompletionsAnthropicAutoCache(account, mappedModel, body, anthropicReq)

	logger.L().Debug("gateway forward_as_chat_completions: model mapping applied",
		zap.Int64("account_id", account.ID),
		zap.String("original_model", originalModel),
		zap.String("mapped_model", mappedModel),
		zap.Bool("client_stream", clientStream),
	)

	// 5. Marshal Anthropic request body
	anthropicBody, err := json.Marshal(anthropicReq)
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}
	if !account.IsOAuth() {
		// OAuth accounts get their id from the mimicry below.
		anthropicBody = withChatCompletionsMetadataUserID(body, anthropicBody)
		if account.Platform == PlatformAnthropic && account.Type == AccountTypeAPIKey && isClaudeAnthropicModel(mappedModel) {
			anthropicBody = withClaudeChatSessionFallback(c, anthropicBody)
		}
	}

	// 6. Apply Claude Code mimicry for OAuth accounts.
	// Chat Completions 协议进来的请求永远不是 Claude Code 客户端，所以对 OAuth 账号
	// 必须完整执行 /v1/messages 主路径上的伪装链路（system 重写 + normalize + metadata 注入），
	// 否则会被 Anthropic 判为第三方应用并扣 extra usage。
	// 见 applyClaudeCodeOAuthMimicryToBody 的 godoc。
	isClaudeCode := false
	shouldMimicClaudeCode := account.IsOAuth() && !isClaudeCode

	if shouldMimicClaudeCode {
		anthropicBody = s.applyClaudeCodeOAuthMimicryToBody(ctx, c, account, anthropicBody, anthropicReq.System, mappedModel)
	}

	// 7. Enforce cache_control block limit
	anthropicBody = enforceCacheControlLimit(anthropicBody)

	// 8. Get access token
	token, tokenType, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, fmt.Errorf("get access token: %w", err)
	}

	// 9. Get proxy URL
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	// 10. Build and send the request, recovering a concurrent token rotation once.
	var upstreamReq *http.Request
	var forwardedBody []byte
	var resp *http.Response
	for retriedRotatedToken, retriedSignature := false, false; ; {
		upstreamCtx, releaseUpstreamCtx := detachStreamUpstreamContext(ctx, reqStream)
		upstreamReq, forwardedBody, err = s.buildUpstreamRequest(upstreamCtx, c, account, anthropicBody, token, tokenType, mappedModel, reqStream, shouldMimicClaudeCode)
		releaseUpstreamCtx()
		if err != nil {
			return nil, fmt.Errorf("build upstream request: %w", err)
		}
		resp, err = sendWithFailover(upstreamReq, account, func(req *http.Request) (*http.Response, error) {
			return s.doAnthropicUpstream(req, proxyURL, account, s.tlsFPProfileService.ResolveTLSProfile(account))
		})
		s.rateLimitService.observeQualityResponse(upstreamReq.Context(), account, resp, err)
		if err != nil {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			return nil, s.handleUpstreamTransportError(ctx, c, account, err, OpsUpstreamErrorEvent{
				UpstreamURL: safeUpstreamURL(upstreamReq.URL.String()),
			})
		}
		if resp.StatusCode == http.StatusUnauthorized && !retriedRotatedToken {
			if rotatedToken := s.rotatedClaudeAccessToken(ctx, account, token); rotatedToken != "" {
				_ = resp.Body.Close()
				token = rotatedToken
				retriedRotatedToken = true
				continue
			}
		}
		if resp.StatusCode == http.StatusBadRequest && !retriedSignature {
			// A replayed signature the upstream rejects: retry once without thinking blocks.
			// This does not read the rectifier switches (Enabled, ThinkingSignatureEnabled,
			// APIKeySignatureEnabled): main never sent these blocks on this path, so an API key
			// account on default settings would otherwise get a 400 that main did not produce.
			if deletions := thinkingBlockDeletions(anthropicBody); len(deletions) > 0 {
				respBody, _ := s.readUpstreamErrorBody(resp)
				_ = resp.Body.Close()
				resp.Body = io.NopCloser(bytes.NewReader(respBody))
				// settingService only supplies the custom API key keywords and may be nil.
				if s.isThinkingBlockSignatureError(respBody) || (s.settingService != nil && s.isSignatureErrorPattern(ctx, account, respBody)) {
					if retryBody, ok := applyJSONSpanEdits(anthropicBody, deletions); ok {
						anthropicBody = retryBody
						retriedSignature = true
						continue
					}
				}
			}
		}
		break
	}
	defer func() { _ = resp.Body.Close() }()

	// Bill the final Anthropic effort after conversion and account normalization.
	// For example, OpenAI xhigh is forwarded as output_config.effort=max.
	reasoningEffort := NormalizeClaudeOutputEffort(gjson.GetBytes(forwardedBody, "output_config.effort").String())
	reasoningEffort = ApplyThinkingEnabledFallback(reasoningEffort, forwardedBody, mappedModel)

	// 12. Handle error response with failover
	if resp.StatusCode >= 400 {
		respBody, _ := s.readUpstreamErrorBody(resp)
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(respBody))

		upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
		upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)

		safeguardHit := MarkClaudeSafeguardError(c, claudeAccountPlatform(account), resp.StatusCode, respBody, nil)
		if isAnthropicCompatSafetyRejection(respBody) {
			writeGatewayCCError(c, http.StatusForbidden, "permission_error", upstreamMsg)
			MarkResponseCommitted(c)
			return nil, fmt.Errorf("upstream safety rejection: %s", upstreamMsg)
		}

		// Apply account policies even for statuses outside the default failover list.
		shouldDisable := false
		if !safeguardHit && s.rateLimitService != nil {
			shouldDisable = s.rateLimitService.HandleUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
		}
		if !safeguardHit && (shouldDisable || s.shouldFailoverUpstreamError(resp.StatusCode)) {
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: resp.StatusCode,
				UpstreamRequestID:  resp.Header.Get("x-request-id"),
				UpstreamURL:        safeUpstreamURL(upstreamReq.URL.String()),
				Kind:               "failover",
				Message:            upstreamMsg,
			})
			return nil, &UpstreamFailoverError{
				StatusCode:             resp.StatusCode,
				ResponseBody:           respBody,
				RetryableOnSameAccount: !shouldDisable && account.IsPoolMode() && account.IsPoolModeRetryableStatus(resp.StatusCode),
			}
		}

		// Non-failover error: keep the upstream status in Ops, but do not leak
		// upstream-only statuses or messages (for example 410 Gone from a
		// migrated base URL) to the client. Configured passthrough rules win.
		setOpsUpstreamError(c, resp.StatusCode, upstreamMsg, "")
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			ProxyID:            opsUpstreamProxyID(account),
			ProxyName:          opsUpstreamProxyName(account),
			Platform:           account.Platform,
			AccountID:          account.ID,
			AccountName:        account.Name,
			UpstreamStatusCode: resp.StatusCode,
			UpstreamRequestID:  resp.Header.Get("x-request-id"),
			Kind:               "http_error",
			Message:            upstreamMsg,
		})
		if status, errType, errMsg, matched := applyErrorPassthroughRule(
			c, account.Platform, resp.StatusCode, respBody,
			http.StatusBadGateway, "server_error", "Upstream request failed",
		); matched {
			writeGatewayCCError(c, status, errType, errMsg)
			return nil, fmt.Errorf("upstream error: %d (passthrough rule matched)", resp.StatusCode)
		}

		statusCode, message := mapCompatClientError(resp.StatusCode, upstreamMsg)
		if account != nil && account.IsBedrock() && isBedrockContentFilterError(resp.StatusCode, respBody) && upstreamMsg != "" {
			statusCode, message = http.StatusBadRequest, upstreamMsg
		}
		errType := compatClientErrorType(statusCode)
		if errType == "invalid_request_error" && gatewayErrorStreamStarted(c) {
			// A queue heartbeat already committed the SSE response. Send the
			// parameter error as a data frame, not a second HTTP response.
			MarkOpsStreamError(c, errType, message, statusCode)
			writeChatCompletionsError(c, statusCode, errType, message)
		} else {
			writeGatewayCCError(c, statusCode, errType, message)
		}
		return nil, fmt.Errorf("upstream error: %d %s", resp.StatusCode, upstreamMsg)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 && s.rateLimitService != nil && account.IsAnthropicOAuthOrSetupToken() {
		s.rateLimitService.UpdateSessionWindow(ctx, account, resp.Header)
	}

	// 13. Handle normal response
	// Read Anthropic SSE → convert to Responses events → convert to CC format
	var result *ForwardResult
	var handleErr error
	if len(anthropicReq.StopSeqs) > 0 {
		c.Set(anthropicCompatStopsKey, anthropicReq.StopSeqs)
		defer c.Set(anthropicCompatStopsKey, nil)
	}
	if clientStream {
		writerSizeBeforeStream := c.Writer.Size()
		result, handleErr = s.handleCCStreamingFromAnthropic(resp, c, originalModel, mappedModel, reasoningEffort, startTime)
		var sseErr *sseStreamErrorEventError
		switch {
		case errors.As(handleErr, &sseErr):
			var partialUsage *ClaudeUsage
			if result != nil {
				partialUsage = &result.Usage
			} else if sseErr.ObservedUsage != nil {
				partialUsage = sseErr.ObservedUsage
			}
			if MarkClaudeSafeguardError(c, claudeAccountPlatform(account), http.StatusOK, []byte(sseErr.RawData), partialUsage) {
				msg := ""
				if mark := GetOpsCyberPolicy(c); mark != nil {
					msg = mark.Message
				}
				if msg == "" {
					msg = "Request blocked by upstream safeguards"
				}
				setOpsUpstreamError(c, http.StatusBadRequest, msg, truncateString(sseErr.RawData, 2048))
				if c.Writer.Size() == writerSizeBeforeStream {
					writeGatewayCCError(c, http.StatusBadRequest, "invalid_request_error", msg)
				}
				return result, fmt.Errorf("claude safeguard: %s", msg)
			}
			policyErr := s.sseStreamErrorEventFailover(ctx, c, account, resp, sseErr.RawData, mappedModel, c.Writer.Size() != writerSizeBeforeStream)
			if result != nil || c.Writer.Size() != writerSizeBeforeStream {
				return result, errors.New("stream usage incomplete: upstream semantic stream failure")
			}
			return nil, policyErr
		case errors.Is(handleErr, errAnthropicNativeStreamIdle) && s.rateLimitService != nil:
			s.rateLimitService.HandleStreamTimeout(ctx, account, originalModel)
		}
	} else {
		writerSizeBeforeBody := c.Writer.Size()
		result, handleErr = s.handleCCBufferedFromAnthropic(resp, c, originalModel, mappedModel, reasoningEffort, startTime)
		var sseErr *sseStreamErrorEventError
		if errors.As(handleErr, &sseErr) {
			policyErr := s.sseStreamErrorEventFailover(ctx, c, account, resp, sseErr.RawData, mappedModel, c.Writer.Size() != writerSizeBeforeBody)
			if result != nil || c.Writer.Size() != writerSizeBeforeBody {
				return result, errors.New("stream usage incomplete: upstream semantic stream failure")
			}
			return nil, policyErr
		}
	}

	attachClaudeCodeMimicInjection(c, account, result)
	if result != nil {
		UpdateOpsCyberPolicyUsage(c, result.Usage.InputTokens+result.Usage.CacheCreationInputTokens+result.Usage.CacheReadInputTokens, result.Usage.OutputTokens)
	}
	return result, handleErr
}

// extractCCReasoningEffortFromBody reads reasoning effort from a Chat Completions
// request body. It checks both nested (reasoning.effort) and flat (reasoning_effort)
// formats used by OpenAI-compatible clients.
func extractCCReasoningEffortFromBody(body []byte, modelCandidates ...string) *string {
	raw := strings.TrimSpace(gjson.GetBytes(body, "reasoning.effort").String())
	if raw == "" {
		raw = strings.TrimSpace(gjson.GetBytes(body, "reasoning_effort").String())
	}
	if raw == "" {
		return nil
	}
	model := firstNonEmpty(modelCandidates...)
	if model == "" {
		model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
	}
	normalized := normalizeOpenAIUsageReasoningEffort(raw, model)
	if normalized == "" {
		return nil
	}
	return &normalized
}

// chatReplaysAnthropicThinking reports whether Chat carries signed thinking blocks for the
// upstream model: one that signs them, under a name /v1/messages also treats as Claude.
// A prefixed spelling such as anthropic/claude-opus-5-5 passes the first test only.
func chatReplaysAnthropicThinking(mappedModel string) bool {
	return isClaude55SignedThinkingModel(mappedModel) && ShouldPreFilterThinkingBlocks(mappedModel)
}

// thinkingBlockDeletions returns the edits that delete the thinking and redacted_thinking
// blocks of an Anthropic request, and any message left empty, each with one adjacent comma.
// It only reads body. Applying the edits leaves every other byte as first sent.
func thinkingBlockDeletions(body []byte) []jsonSpanEdit {
	view := openAIWSPayloadStringView(body)
	var edits []jsonSpanEdit
	deleteItems := func(items []gjson.Result, drop func(gjson.Result) bool) {
		kept := false
		for i, item := range items {
			if !drop(item) {
				kept = true
				continue
			}
			start, end := item.Index, item.Index+len(item.Raw)
			if kept {
				start = items[i-1].Index + len(items[i-1].Raw)
			} else if i+1 < len(items) {
				end = items[i+1].Index
			}
			edits = append(edits, jsonSpanEdit{start: start, end: end, originalRaw: view[start:end]})
		}
	}
	isThinking := func(block gjson.Result) bool {
		t := block.Get("type").String()
		return t == "thinking" || t == "redacted_thinking"
	}
	deleteItems(gjson.Get(view, "messages").Array(), func(msg gjson.Result) bool {
		content := msg.Get("content")
		if !content.IsArray() {
			return false
		}
		blocks := content.Array()
		if len(blocks) > 0 && !slices.ContainsFunc(blocks, func(b gjson.Result) bool { return !isThinking(b) }) {
			return true
		}
		deleteItems(blocks, isThinking)
		return false
	})
	return edits
}

// handleCCBufferedFromAnthropic reads Anthropic SSE events, assembles the full
// response, then converts Anthropic → Responses → Chat Completions.
func (s *GatewayService) handleCCBufferedFromAnthropic(
	resp *http.Response,
	c *gin.Context,
	originalModel string,
	mappedModel string,
	reasoningEffort *string,
	startTime time.Time,
) (*ForwardResult, error) {
	observer := beginUpstreamResponseModelObservation(c)
	requestID := resp.Header.Get("x-request-id")

	var finalResp *apicompat.AnthropicResponse
	var usage ClaudeUsage
	streamStatus := newAnthropicCompatStream(s.cfg, c, resp, "anthropic buffered", requestID)
	defer streamStatus.stop()

	for {
		event, payload, ok := streamStatus.nextEvent()
		if !ok {
			break
		}
		observeAnthropicUpstreamResponseModel(c, []byte(payload))

		observer.ObserveAnthropic([]byte(payload))
		MarkClaudeRefusalPayload(c, PlatformAnthropic, []byte(payload), &usage)
		usage.observeAntiDistillationEvent([]byte(payload))
		streamStatus.observeWithUsage(&event, payload, &usage)
		if event.Type == "error" || streamStatus.upstreamErrType != "" {
			break
		}

		// message_start carries the initial response structure and cache usage
		if event.Type == "message_start" && event.Message != nil {
			finalResp = event.Message
			mergeAnthropicUsage(&usage, event.Message.Usage)
		}

		// message_delta carries final usage and stop_reason
		if event.Type == "message_delta" {
			if event.Usage != nil {
				mergeAnthropicUsage(&usage, *event.Usage)
			}
			if event.Delta != nil && event.Delta.StopReason != "" && finalResp != nil {
				finalResp.StopReason = apicompat.AnthropicStopReasonPtr(event.Delta.StopReason)
			}
		}
		if event.Type == "content_block_start" && event.ContentBlock != nil && finalResp != nil {
			finalResp.Content = append(finalResp.Content, *event.ContentBlock)
		}
		if event.Type == "content_block_delta" && event.Delta != nil && finalResp != nil && event.Index != nil {
			idx := *event.Index
			if idx >= 0 && idx < len(finalResp.Content) {
				switch event.Delta.Type {
				case "text_delta":
					finalResp.Content[idx].Text += event.Delta.Text
				case "thinking_delta":
					finalResp.Content[idx].Thinking += event.Delta.Thinking
				case "signature_delta":
					finalResp.Content[idx].Signature += event.Delta.Signature
				case "input_json_delta":
					finalResp.Content[idx].Input = appendRawJSON(finalResp.Content[idx].Input, event.Delta.PartialJSON)
				}
			}
		}
	}

	if failure := streamStatus.failure(); failure != nil {
		_ = resp.Body.Close()
		isSafeguard := streamStatus.upstreamErrPayload != "" && MarkClaudeSafeguardError(c, PlatformAnthropic, http.StatusOK, []byte(streamStatus.upstreamErrPayload), &usage)
		var sseErr *sseStreamErrorEventError
		if errors.As(failure.err, &sseErr) && !usage.hasObservedTokens() && !isAnthropicCompatSafetyRejection([]byte(sseErr.RawData)) {
			return nil, failure.err
		}

		result := &ForwardResult{
			UpstreamResponseServiceTier: observer.ServiceTier(),
			RequestID:                   requestID,
			UpstreamHeaders:             resp.Header,
			Usage:                       usage,
			Model:                       originalModel,
			UpstreamModel:               mappedModel,
			ReasoningEffort:             reasoningEffort,
			Stream:                      false,
			ClientDisconnect:            streamStatus.clientDisconnected,
			Duration:                    time.Since(startTime),
		}
		applyObservedGatewayResponseModel(c, result)
		if !streamStatus.clientDisconnected {
			if isSafeguard {
				writeGatewayCCError(c, http.StatusBadRequest, "invalid_request_error", failure.message)
				if !usage.hasObservedTokens() {
					result = nil
				}
				return result, failure.err
			}
			if isAnthropicCompatSafetyRejection([]byte(extractCompatFailurePayload(failure.err))) {
				writeGatewayCCError(c, http.StatusForbidden, "permission_error", failure.message)
				if !usage.hasObservedTokens() {
					result = nil
				}
				return result, fmt.Errorf("upstream safety rejection: %s", failure.message)
			}
			errType, message := clientFacingUpstreamErrorPayload(failure.errType, failure.message, extractCompatFailurePayload(failure.err))
			writeGatewayCCError(c, http.StatusBadGateway, errType, message)
		}
		if !usage.hasObservedTokens() {
			result = nil
		}
		return result, failure.err
	}

	if finalResp == nil {
		writeGatewayCCError(c, http.StatusBadGateway, "server_error", "Upstream stream ended without a response")
		return nil, fmt.Errorf("upstream stream ended without response")
	}

	// Update usage from accumulated delta
	streamStatus.finalizeEmptyCompletionUsage(&usage, nil)
	normalizeAnthropicEventUsageForResponses(&apicompat.AnthropicStreamEvent{Message: finalResp}, usage)

	// Chain: Anthropic → Responses → Chat Completions
	if chatReplaysAnthropicThinking(mappedModel) {
		finalResp.Model = mappedModel
	}
	responsesResp := apicompat.AnthropicToResponsesResponse(finalResp)
	ccResp := apicompat.ResponsesToChatCompletionsWithOptions(responsesResp, originalModel, apicompat.ResponsesToChatCompletionsOptions{
		AnthropicReasoningDetails: chatReplaysAnthropicThinking(mappedModel),
	})

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	// 非流式响应必须是 application/json。上游被强制流式后会返回
	// Content-Type: text/event-stream，经 WriteFilteredHeaders 透传后会污染
	// 响应头；而 c.Data/c.JSON 走 Gin 的 writeContentType（仅当头不存在时才设置），
	// 无法覆盖已存在的 SSE 头。这里显式 Set 强制改回 JSON，避免下游中间层
	// （如 new-api）按 Content-Type 误判为流式。
	c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	// Marshal then bytes-replace so tool name mapping is reversed at byte level
	// (parity with Parrot non-stream flow that marshals → restore → emit).
	renderErrorsBefore := len(c.Errors)
	if respBytes, err := json.Marshal(ccResp); err == nil {
		respBytes = reverseToolNamesIfPresent(c, respBytes)
		c.Data(http.StatusOK, "application/json; charset=utf-8", respBytes)
	} else {
		c.JSON(http.StatusOK, ccResp)
	}

	usage.antiDistillationCompleted = true
	result := &ForwardResult{
		UpstreamResponseServiceTier: observer.ServiceTier(),
		RequestID:                   requestID,
		UpstreamHeaders:             resp.Header,
		Usage:                       usage,
		Model:                       originalModel,
		UpstreamModel:               mappedModel,
		ReasoningEffort:             reasoningEffort,
		Stream:                      false,
		ClientDisconnect:            streamStatus.clientDisconnected,
		Duration:                    time.Since(startTime),
	}
	applyObservedGatewayResponseModel(c, result)
	if err := anthropicBufferedWriteFailure(c, streamStatus, renderErrorsBefore); err != nil {
		result.ClientDisconnect = true
		return result, err
	}
	return result, nil
}

// ccUpstreamPingHoldBeforeOutput 是 Chat Completions 兼容流在写出首段内容前
// 暂不转发上游 ping 的最长时长。窗口内流体 error 事件仍可故障转移；窗口过后
// 恢复转发心跳，远低于常见代理 60–100 秒的空闲超时。
const ccUpstreamPingHoldBeforeOutput = 30 * time.Second

// ccPingHoldContextKey 仅供测试在单个请求的 gin.Context 上覆盖保留时长
// （值为 time.Duration）；生产代码不设置该键。
const ccPingHoldContextKey = "sub2api.cc_upstream_ping_hold"

func ccUpstreamPingHold(c *gin.Context) time.Duration {
	if c != nil {
		if v, ok := c.Get(ccPingHoldContextKey); ok {
			if hold, ok := v.(time.Duration); ok {
				return hold
			}
		}
	}
	return ccUpstreamPingHoldBeforeOutput
}

// handleCCStreamingFromAnthropic reads Anthropic SSE events, converts each
// to Responses events, then to Chat Completions chunks, and writes them.
func (s *GatewayService) handleCCStreamingFromAnthropic(
	resp *http.Response,
	c *gin.Context,
	originalModel string,
	mappedModel string,
	reasoningEffort *string,
	startTime time.Time,
) (*ForwardResult, error) {
	observer := beginUpstreamResponseModelObservation(c)
	requestID := resp.Header.Get("x-request-id")

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)

	// Use Anthropic→Responses state machine, then convert Responses→CC
	anthState := apicompat.NewAnthropicEventToResponsesState()
	anthState.Model = originalModel
	anthState.PreserveThinkingSignatures = chatReplaysAnthropicThinking(mappedModel)
	ccState := apicompat.NewResponsesEventToChatState()
	ccState.Model = originalModel
	ccState.AnthropicReasoningDetails = chatReplaysAnthropicThinking(mappedModel)
	toolNameRestorer := newToolNameStreamRestorer(toolNameRewriteFromContext(c))

	var usage ClaudeUsage
	var firstTokenMs *int
	firstChunk := true
	writerSizeBeforeStream := c.Writer.Size()
	streamStartedAt := time.Now()
	pingHold := ccUpstreamPingHold(c)

	stream := newAnthropicCompatStream(s.cfg, c, resp, "forward_as_cc", requestID)
	defer stream.stop()

	resultWithUsage := func() *ForwardResult {
		result := &ForwardResult{
			UpstreamResponseServiceTier: observer.ServiceTier(),
			RequestID:                   requestID,
			UpstreamHeaders:             resp.Header,
			Usage:                       usage,
			Model:                       originalModel,
			UpstreamModel:               mappedModel,
			ReasoningEffort:             reasoningEffort,
			Stream:                      true,
			Duration:                    time.Since(startTime),
			FirstTokenMs:                firstTokenMs,
			ClientDisconnect:            stream.clientDisconnected,
		}
		applyObservedGatewayResponseModel(c, result)
		return result
	}

	writeChunk := func(chunk apicompat.ChatCompletionsChunk) bool {
		sse, err := apicompat.ChatChunkToSSE(chunk)
		if err != nil {
			return false
		}
		// Reverse tool name mapping: fake → real, per-chunk bytes.Replace.
		// c 可能持有请求侧注入的 ToolNameRewrite；无则仅做静态前缀还原。
		out := reverseToolNamesIfPresentString(c, sse)
		if _, err := fmt.Fprint(c.Writer, out); err != nil {
			return true // client disconnected
		}
		return false
	}

	processAnthropicEvent := func(event *apicompat.AnthropicStreamEvent) {
		if event == nil {
			return
		}
		if event.Type == "ping" {
			if stream.clientDisconnected {
				return
			}
			// 首段输出前暂不转发上游 ping：一旦写出字节，流内 error 事件就不能再
			// 故障转移到其他账号，客户端只会收到 HTTP 200 + 心跳 + 错误帧。
			// 超过保留时长仍无输出时恢复转发，避免上游长时间只发 ping 触发空闲超时。
			if c.Writer.Size() == writerSizeBeforeStream && time.Since(streamStartedAt) < pingHold {
				return
			}
			if _, err := fmt.Fprint(c.Writer, ": ping\n\n"); err != nil {
				stream.markClientDisconnected()
				return
			}
			if err := FlushGatewayResponse(c.Writer); err != nil {
				stream.markClientDisconnected()
			}
			return
		}
		if firstChunk {
			firstChunk = false
			ms := int(time.Since(startTime).Milliseconds())
			firstTokenMs = &ms
		}

		// Extract usage from message_delta
		if event.Type == "message_delta" && event.Usage != nil {
			mergeAnthropicUsage(&usage, *event.Usage)
		}
		// Also capture usage from message_start (carries cache fields)
		if event.Type == "message_start" && event.Message != nil {
			mergeAnthropicUsage(&usage, event.Message.Usage)
		}
		if stream.clientDisconnected {
			return
		}

		// Keep the outward Responses/Chat usage on the same normalized buckets used
		// for billing, including converter handlers that consume event usage.
		syncAnthropicResponsesUsage(anthState, usage)
		normalizeAnthropicEventUsageForResponses(event, usage)

		// Chain: Anthropic event → Responses events → CC chunks
		responsesEvents := apicompat.AnthropicEventToResponsesEvents(event, anthState)
		for _, resEvt := range responsesEvents {
			ccChunks := apicompat.ResponsesEventToChatChunks(&resEvt, ccState)
			for _, chunk := range ccChunks {
				if disconnected := writeChunk(chunk); disconnected {
					stream.markClientDisconnected()
					return
				}
			}
		}
		if err := FlushGatewayResponse(c.Writer); err != nil {
			stream.markClientDisconnected()
		}
	}

	for {
		event, payload, ok := stream.nextEvent()
		if !ok {
			break
		}
		observeAnthropicUpstreamResponseModel(c, []byte(payload))

		ccState.IncludeUsage = ccState.IncludeUsage || anthropicChatStreamHasUsage(&event, payload)

		observer.ObserveAnthropic([]byte(payload))
		stream.observeWithUsage(&event, payload, &usage)
		MarkClaudeRefusalPayload(c, PlatformAnthropic, []byte(payload), &usage)
		if event.Type == "message_stop" {
			continue
		}
		if stream.upstreamErrType != "" {
			break
		}
		if toolNameRestorer == nil {
			processAnthropicEvent(&event)
		} else {
			var restored [2][]byte
			n := toolNameRestorer.restoreInto(streamEventBytes(payload), &restored)
			for _, data := range restored[:n] {
				var restoredEvent apicompat.AnthropicStreamEvent
				if json.Unmarshal(data, &restoredEvent) == nil {
					processAnthropicEvent(&restoredEvent)
				}
			}
		}
	}
	flushToolNameCarry(c, c.Writer.Size() != writerSizeBeforeStream, toolNameRestorer, processAnthropicEvent)
	if stream.upstreamErrPayload != "" {
		MarkClaudeSafeguardError(c, "", http.StatusOK, []byte(stream.upstreamErrPayload), &usage)
	}
	if failure := stream.failure(); failure != nil {
		return finishAnthropicCompatStreamFailure(c, writerSizeBeforeStream, failure, resultWithUsage(), func() {
			writeAnthropicCompatCCStreamFailure(c, failure)
		})
	}
	if stream.clientDisconnected {
		return resultWithUsage(), nil
	}

	// Finalize both state machines
	stream.finalizeEmptyCompletionUsage(&usage, anthState)
	finalResEvents := apicompat.FinalizeAnthropicResponsesStream(anthState)
	for _, resEvt := range finalResEvents {
		ccChunks := apicompat.ResponsesEventToChatChunks(&resEvt, ccState)
		for _, chunk := range ccChunks {
			if writeChunk(chunk) {
				stream.markClientDisconnected()
				return resultWithUsage(), stream.failure().err
			}
		}
	}
	finalCCChunks := apicompat.FinalizeResponsesChatStream(ccState)
	for _, chunk := range finalCCChunks {
		if writeChunk(chunk) {
			stream.markClientDisconnected()
			return resultWithUsage(), stream.failure().err
		}
	}

	// Write [DONE] marker
	if _, err := fmt.Fprint(c.Writer, "data: [DONE]\n\n"); err != nil {
		stream.markClientDisconnected()
		return resultWithUsage(), stream.failure().err
	}
	if err := FlushGatewayResponse(c.Writer); err != nil {
		stream.markClientDisconnected()
	}

	if stream.clientDisconnected {
		return resultWithUsage(), stream.failure().err
	}
	return resultWithUsage(), nil
}

// writeGatewayCCError writes an error in OpenAI Chat Completions format for
// the Anthropic-upstream CC forwarding path. When a slot-wait keepalive has
// already committed HTTP 200 text/event-stream headers, emit an SSE error
// data frame instead of raw JSON.
func writeGatewayCCError(c *gin.Context, statusCode int, errType, message string) {
	MarkResponseCommitted(c)
	if gatewaySSEStarted(c) {
		MarkOpsStreamError(c, errType, message, statusCode)
		payload, err := json.Marshal(gin.H{
			"error": gin.H{
				"type":    errType,
				"message": message,
			},
		})
		if err == nil {
			_, _ = io.WriteString(c.Writer, "data: "+string(payload)+"\n\n")
			c.Writer.Flush()
		}
		return
	}
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}

// anthropicChatStreamHasUsage distinguishes an explicit zero-valued usage object
// from omitted/null usage before the Anthropic→Responses conversion loses that distinction.
func anthropicChatStreamHasUsage(event *apicompat.AnthropicStreamEvent, payload string) bool {
	switch event.Type {
	case "message_start":
		return event.Message != nil && gjson.Get(payload, "message.usage").IsObject()
	case "message_delta":
		return event.Usage != nil
	default:
		return false
	}
}
