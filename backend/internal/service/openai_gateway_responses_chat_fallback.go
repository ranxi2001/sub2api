package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

const OpenAIResponsesToolsUnsupportedReason GatewayFailureReason = "openai_responses_tools_unsupported"

// Check the request, not the mapped model. A chat-only account can hide the
// original model's requirements behind an alias. Never inspect tool schemas
// or strings containing serialized JSON as if they were media parts.
func responsesNativeMedia(tools []apicompat.ResponsesTool, input json.RawMessage) string {
	for _, tool := range tools {
		if tool.Type == "video_read" {
			return "video input"
		}
	}
	items := parseRawJSONView(input)
	if !items.IsArray() {
		return ""
	}
	var feature string
	visit := func(part gjson.Result) {
		typ := part.Get("type").String()
		switch {
		case isCodexVideoCallItemType(typ), typ == "input_video_reference":
			feature = "video input"
		case typ == "input_audio", typ == "content_part_buffer_reference":
			feature = "audio input"
		}
	}
	items.ForEach(func(_, item gjson.Result) bool {
		visit(item)
		for _, key := range []string{"content", "output"} {
			parts := item.Get(key)
			if parts.IsObject() {
				visit(parts)
			} else if parts.IsArray() {
				parts.ForEach(func(_, part gjson.Result) bool { visit(part); return feature == "" })
			}
			if feature != "" {
				return false
			}
		}
		return true
	})
	return feature
}

// forwardResponsesViaRawChatCompletions serves /v1/responses clients through an
// upstream that only supports /v1/chat/completions.
func (s *OpenAIGatewayService) forwardResponsesViaRawChatCompletions(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	startTime time.Time,
) (*OpenAIForwardResult, error) {
	return s.forwardResponsesViaRawChatCompletionsWithModel(ctx, c, account, body, startTime, "")
}

func (s *OpenAIGatewayService) forwardResponsesViaRawChatCompletionsWithModel(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	startTime time.Time,
	compactFallback string,
) (*OpenAIForwardResult, error) {
	if diagnosticRequestedReasoningEffortFromContext(ctx) == nil {
		ctx = WithRawRequestedReasoningEffort(ctx, body)
	}

	compactSource := body
	body, _ = apicompat.ApplyCodexLegacyContext(ctx, body)

	// DeepSeek 原生 /responses 不认识 compaction_trigger：remote compaction v2 会得到
	// reasoning+message 而非 compaction item，Codex 判 fatal。这里改写成普通总结回合
	// （剥 trigger + 注入总结指令 + 强制非流式），回程再合成 compaction item。
	compact := isOpenAINativeCompactionV2(c) && HasCompactionTriggerInInput(body)
	if compact {
		rewritten, err := buildDeepSeekCompactChatBody(body)
		if err != nil {
			writeOpenAIResponsesFallbackError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return nil, fmt.Errorf("build deepseek compact chat body: %w", err)
		}
		body = rewritten
		logger.L().Info("openai responses chat fallback: deepseek compact request rewritten",
			zap.Int64("account_id", account.ID),
			zap.Int("rewritten_body_bytes", len(body)),
		)
	}

	var responsesReq apicompat.ResponsesRequest
	if err := json.Unmarshal(body, &responsesReq); err != nil {
		return nil, rejectGatewayRequest(c, writeOpenAIResponsesFallbackError, "Failed to parse request body", fmt.Errorf("parse responses request: %w", err))
	}
	originalModel := strings.TrimSpace(responsesReq.Model)
	if originalModel == "" {
		return nil, rejectGatewayRequest(c, writeOpenAIResponsesFallbackError, "model is required", fmt.Errorf("missing model in request"))
	}

	clientStream := responsesReq.Stream
	// Codex omits reasoning.summary when configured with summary=none.
	// Only an explicit summary request enables plaintext summaries.
	suppressSummary := responsesReq.Reasoning == nil || strings.TrimSpace(responsesReq.Reasoning.Summary) == "" || strings.EqualFold(strings.TrimSpace(responsesReq.Reasoning.Summary), "none")
	// custom 工具（如 codex 的 exec）降级为 function 工具转发，回程需按名字还原为
	// custom_tool_call 项，先记下名字集合；tool_search 工具同理，回程还原为
	// tool_search_call 项；namespace 子工具（如 MCP 工具）摊平转发，回程按映射还原
	// 为带 namespace 字段的 function_call 项。
	effectiveTools, err := apicompat.EffectiveResponsesTools(&responsesReq)
	if err != nil {
		return nil, rejectGatewayRequest(c, writeOpenAIResponsesFallbackError, err.Error(), fmt.Errorf("resolve responses tools: %w", err))
	}
	billingModel := resolveOpenAIForwardModel(account, originalModel, "")
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	if compactFallback != "" {
		upstreamModel = normalizeOpenAIModelForUpstream(account, compactFallback)
	}
	if cappedBody, changed, policyErr := enforceOpenAIGPT63PersistentCeilingFromContext(ctx, account, upstreamModel, body); policyErr != nil {
		if IsReasoningEffortPolicyDenied(policyErr) {
			writeOpenAIReasoningEffortPolicyDeniedResponse(c, policyErr)
		}
		return nil, policyErr
	} else if changed {
		body = cappedBody
		if responsesReq.Reasoning != nil {
			responsesReq.Reasoning.Effort = gjson.GetBytes(body, "reasoning.effort").String()
		}
	}
	if err := validateGPT61CompatRequest(body, upstreamModel); err != nil {
		return nil, rejectGatewayRequest(c, writeOpenAIResponsesFallbackError, err.Error(), err)
	}
	feature := responsesNativeMedia(effectiveTools, responsesReq.Input)
	if feature != "" || (openai.RequiresResponsesForToolCalls(upstreamModel) && len(effectiveTools) > 0) {
		if feature == "" {
			feature = "tool calls"
		}
		err := fmt.Errorf("%s requires Responses for %s; this account only supports Chat Completions", normalizeKnownOpenAICodexModel(upstreamModel), feature)
		// A managed gateway can select another account. Do not commit an error or
		// attempt a lossy Chat conversion before the existing failover loop runs.
		// Direct/single-account callers have no selector and keep their JSON 400.
		if s.accountRepo != nil {
			return nil, &UpstreamFailoverError{
				StatusCode:        http.StatusBadRequest,
				Stage:             GatewayFailureStageRequestCompatibility,
				Scope:             GatewayFailureScopeRequest,
				Reason:            OpenAIResponsesToolsUnsupportedReason,
				NextAccountAction: NextAccountRetry,
				ClientStatusCode:  http.StatusBadRequest,
				ClientMessage:     err.Error(),
			}
		}
		return nil, rejectGatewayRequest(c, writeOpenAIResponsesFallbackError, err.Error(), err)
	}
	customTools := apicompat.CustomToolNames(effectiveTools)
	functionTools := apicompat.FunctionToolNames(effectiveTools)
	toolSearch := apicompat.HasToolSearchTool(effectiveTools)
	namespaceTools := apicompat.NamespaceToolNames(effectiveTools)

	// 自愈回写：历史里带明文 summary 的 reasoning item 刷新进缓存，覆盖 Redis
	// 被 flush / 跨实例漂移后同 id 的 encrypted-only 副本无法再取明文的情况。
	s.recacheReasoningItemsFromInput(responsesReq.Input)

	chatReq, err := apicompat.ResponsesToChatCompletionsRequestWithOptions(&responsesReq, &apicompat.ResponsesToChatOptions{
		PreserveFileIDs:      supportsDeepSeekFileIDs(account),
		ReasoningContentByID: s.reasoningContentByID,
	})
	if err != nil {
		return nil, rejectGatewayRequest(c, writeOpenAIResponsesFallbackError, err.Error(), fmt.Errorf("convert responses to chat completions: %w", err))
	}

	chatReq.Model = upstreamModel
	if openai.GPT63ModelID(upstreamModel) != "" || openai.GPT62ModelID(upstreamModel) != "" {
		chatReq.Temperature = nil
		chatReq.TopP = nil
	}
	if clientStream {
		chatReq.StreamOptions = &apicompat.ChatStreamOptions{IncludeUsage: true}
	}

	chatBody, err := json.Marshal(chatReq)
	if err != nil {
		return nil, fmt.Errorf("marshal chat completions fallback request: %w", err)
	}
	if IsCNProvider(account.Platform) {
		if normalized, changed := NormalizeGLMOpenAIReasoningEffort(chatBody, upstreamModel); changed {
			chatBody = normalized
		}
		capped, _, policyErr := applyFinalOpenAIReasoningEffortCeiling(ctx, account, chatBody, upstreamModel)
		if policyErr != nil {
			if IsReasoningEffortPolicyDenied(policyErr) {
				MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
				writeOpenAIResponsesFallbackError(c, http.StatusForbidden, "permission_error", policyErr.Error())
			}
			return nil, policyErr
		}
		chatBody = capped
		reasoningEffort = extractOpenAIReasoningEffortFromBody(chatBody, upstreamModel, billingModel, originalModel)
		reasoningEffort = ApplyThinkingEnabledFallback(reasoningEffort, chatBody, upstreamModel)
	}
	chatBody, err = s.applyOpenAIFastPolicyToBody(ctx, account, upstreamModel, chatBody)
	if err != nil {
		var blocked *OpenAIFastBlockedError
		if errors.As(err, &blocked) {
			writeOpenAIFastPolicyBlockedResponse(c, blocked)
		}
		return nil, err
	}
	// /v1/responses 降级到 raw CC 的出站与 forwardAsRawChatCompletions 共用同一个
	// 独立 Ollama Cloud token 钩子；chatReq.Model 已是模型映射后的 upstreamModel。
	// reasoning 归一化与 raw 路径同序：先归一化 request（历史 assistant 消息的
	// reasoning_content → reasoning）再 clamp max_tokens。
	chatBody = applyRawChatCompletionsReasoningCompatRequest(account, upstreamModel, chatBody)
	chatBody = clampOllamaCloudUpstreamMaxTokens(account, chatBody)
	// DeepSeek 的 /chat/completions 不接受 response_format=json_schema（400
	// "This response_format type is unavailable now"）。Responses 的 text.format
	// json_schema 经 chat 桥原样转成该字段，必须剔除；text / json_object 均可用，
	// 保持原样。剔除后模型退回纯文本输出，Codex 不依赖结构化输出即可继续。
	chatBody = stripDeepSeekUnsupportedChatResponseFormat(account, chatBody)
	chatBody, err = normalizeMistralChatRequest(account, chatBody)
	if err != nil {
		return nil, rejectGatewayRequest(c, writeOpenAIResponsesFallbackError, err.Error(), err)
	}
	// Responses configuration_update items do not survive the Chat conversion.
	// Read the serialized effort, retaining the original thinking hint for providers that use it.
	reasoningEffort := extractOpenAIReasoningEffortFromBody(chatBody, upstreamModel, billingModel, originalModel)
	if account.Platform == PlatformMistral {
		reasoningEffort = ApplyThinkingEnabledFallback(reasoningEffort, chatBody, upstreamModel)
	} else {
		reasoningEffort = ApplyThinkingEnabledFallback(reasoningEffort, body, billingModel)
	}
	// Keep the final outbound tier for usage-time reconciliation. A policy
	// filter that removes the field therefore leaves this nil.
	serviceTier := extractOpenAIServiceTierFromBody(chatBody)

	logger.L().Debug("openai responses: forwarding via raw chat completions",
		zap.Int64("account_id", account.ID),
		zap.String("original_model", originalModel),
		zap.String("billing_model", billingModel),
		zap.String("upstream_model", upstreamModel),
		zap.Bool("stream", clientStream),
	)
	SetOpsUpstreamModel(c, upstreamModel)

	// Build and send upstream request via the shared CC pipeline
	apiKey, targetURL, err := s.resolveCCFallbackTarget(account)
	if err != nil {
		return nil, err
	}
	if _, err := s.admitOpenAITurn(ctx, c, account, upstreamModel); err != nil {
		return nil, err
	}
	resp, err := s.sendCCUpstreamRequest(ctx, c, account, targetURL, chatBody, clientStream, apiKey, account.GetOpenAIUserAgent(), "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		respBody, upstreamMsg, errorBodyComplete := s.readOpenAIUpstreamErrorWithCompleteness(resp)
		if compact {
			logger.L().Warn("openai responses chat fallback: deepseek compact upstream error",
				zap.Int64("account_id", account.ID),
				zap.Int("status", resp.StatusCode),
				zap.String("message", upstreamMsg),
			)
			if compactFallback == "" && errorBodyComplete && !isControlledExperiment(ctx) && !openAIAgentRecoveryPreservesHistory(ctx) &&
				isOpenAICompactModelFailure(resp.StatusCode, upstreamMsg, respBody) {
				fallback := s.resolveOpenAICompactFallbackModel(account, originalModel)
				if fallback != "" && !strings.EqualFold(normalizeOpenAIModelForUpstream(account, fallback), upstreamModel) {
					s.appendOpenAICompactFallbackRetryOps(c, account, resp, respBody, upstreamMsg, false)
					return s.forwardResponsesViaRawChatCompletionsWithModel(ctx, c, account, compactSource, startTime, fallback)
				}
			}
		}
		if foErr := s.failoverOpenAIUpstreamHTTPError(ctx, c, account, resp, respBody, upstreamMsg, upstreamModel); foErr != nil {
			return nil, foErr
		}
		return s.handleErrorResponse(ctx, resp, c, account, chatBody, billingModel)
	}

	var toolTextDecoder *apicompat.DeepSeekToolTextDecoder
	if !compact && len(chatReq.Tools) > 0 && isDeepSeekSemanticsChatUpstream(account, upstreamModel) {
		toolTextDecoder = apicompat.NewDeepSeekToolTextDecoder(chatReq.Tools)
	}
	if clientStream {
		return s.streamChatCompletionsAsResponses(c, resp, account, originalModel, customTools, functionTools, toolSearch, namespaceTools, billingModel, upstreamModel, reasoningEffort, serviceTier, suppressSummary, startTime, toolTextDecoder)
	}
	return s.bufferChatCompletionsAsResponses(c, resp, account, originalModel, customTools, functionTools, toolSearch, namespaceTools, billingModel, upstreamModel, reasoningEffort, serviceTier, suppressSummary, startTime, compact, toolTextDecoder)
}

func (s *OpenAIGatewayService) bufferChatCompletionsAsResponses(
	c *gin.Context,
	resp *http.Response,
	account *Account,
	originalModel string,
	customTools map[string]bool,
	functionTools map[string]bool,
	toolSearch bool,
	namespaceTools map[string]apicompat.NamespacedToolName,
	billingModel string,
	upstreamModel string,
	reasoningEffort *string,
	serviceTier *string,
	suppressSummary bool,
	startTime time.Time,
	compact bool,
	toolTextDecoder *apicompat.DeepSeekToolTextDecoder,
) (*OpenAIForwardResult, error) {
	requestID := resp.Header.Get("x-request-id")
	ccResp, usage, err := s.readCCUpstreamJSONResponse(c, resp, account, upstreamModel, writeOpenAIResponsesFallbackError)
	if err != nil {
		return nil, err
	}
	var toolTextErr error
	if toolTextDecoder != nil && len(ccResp.Choices) > 0 {
		toolTextErr = toolTextDecoder.RecoverMessage(&ccResp.Choices[0].Message, ccResp.Choices[0].FinishReason)
	}
	responsesResp := apicompat.ChatCompletionsResponseToResponses(ccResp, originalModel, customTools, functionTools, toolSearch, namespaceTools)
	if toolTextErr != nil {
		responsesResp.Status = "failed"
		responsesResp.IncompleteDetails = nil
		responsesResp.Output = []apicompat.ResponsesOutput{}
		responsesResp.Error = deepSeekToolTextError(c, requestID, toolTextErr)
	}
	if responsesResp.Status != "completed" {
		usage.CacheReadKnown = false
	}
	recordChatReasoningOnlyFailure(c, requestID, upstreamModel, responsesResp)
	s.cacheReasoningItemsFromOutput(responsesResp.Output)
	if suppressSummary {
		responsesResp.Output = withoutReasoningSummaries(responsesResp.Output)
	}

	if filter := s.openAITextHeaderFilter(account); filter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, filter)
	}
	if compact && responsesResp.Status == "failed" {
		// A failed summary must not become a successful empty compaction item.
		sse, err := apicompat.ResponsesEventToSSE(apicompat.ResponsesStreamEvent{Type: "response.failed", SequenceNumber: 1, Response: responsesResp})
		if err != nil {
			return nil, fmt.Errorf("marshal compact failure: %w", err)
		}
		c.Data(http.StatusOK, "text/event-stream", []byte(sse+"data: [DONE]\n\n"))
	} else if compact {
		summary := compactSummaryTextFromResponses(responsesResp.Output)
		logger.L().Info("openai responses chat fallback: deepseek compact synthesizing",
			zap.Int("upstream_output_items", len(responsesResp.Output)),
			zap.Int("summary_len", len(summary)),
		)
		compactResp := buildDeepSeekCompactResponse(responsesResp, summary)
		// Codex may persist only encrypted_content. Make untagged DeepSeek
		// summaries recognizable on replay without changing the visible text.
		if _, tagged := deepSeekTaggedSummary(summary); !tagged && summary != "" && isDeepSeekSemanticsChatUpstream(account, upstreamModel) {
			compactResp.Output[0].EncryptedContent = "<summary>" + summary + "</summary>"
		}
		encoded, err := json.Marshal(compactResp)
		if err != nil {
			return nil, fmt.Errorf("marshal deepseek compact response: %w", err)
		}
		payload, ok := buildDeepSeekCompactSSEPayload(encoded)
		if !ok {
			return nil, fmt.Errorf("build deepseek compact SSE payload")
		}
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Writer.WriteHeader(http.StatusOK)
		if _, err := c.Writer.Write(payload); err != nil {
			return nil, err
		}
		c.Writer.Flush()
	} else {
		c.JSON(http.StatusOK, responsesResp)
	}

	return &OpenAIForwardResult{
		RequestID:                     requestID,
		UpstreamHeaders:               resp.Header,
		Usage:                         usage,
		Model:                         originalModel,
		BillingModel:                  billingModel,
		UpstreamModel:                 upstreamModel,
		ReasoningEffort:               reasoningEffort,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
		ServiceTier:                   resolvedOpenAIUpstreamServiceTier(c, serviceTier),
		Stream:                        false,
		Duration:                      time.Since(startTime),
		ImageCountUnmeasured:          true,
	}, nil
}

func (s *OpenAIGatewayService) streamChatCompletionsAsResponses(
	c *gin.Context,
	resp *http.Response,
	account *Account,
	originalModel string,
	customTools map[string]bool,
	functionTools map[string]bool,
	toolSearch bool,
	namespaceTools map[string]apicompat.NamespacedToolName,
	billingModel string,
	upstreamModel string,
	reasoningEffort *string,
	serviceTier *string,
	suppressSummary bool,
	startTime time.Time,
	toolTextDecoder *apicompat.DeepSeekToolTextDecoder,
) (*OpenAIForwardResult, error) {
	requestID := resp.Header.Get("x-request-id")
	writeStreamHeaders := newOpenAIStreamHeaderWriter(c, resp.Header, s.openAITextHeaderFilter(account))

	state := apicompat.NewChatCompletionsToResponsesStreamState(originalModel)
	state.CustomTools = customTools
	state.FunctionTools = functionTools
	state.ToolSearchDeclared = toolSearch
	state.NamespaceTools = namespaceTools
	clientDisconnected := false

	writeEvents := func(events []apicompat.ResponsesStreamEvent) {
		// Cache the original completed reasoning items before this write boundary;
		// clients can return the opaque item ID for DeepSeek tool-history replay.
		if suppressSummary {
			events = withoutReasoningSummaryEvents(events)
		}
		if clientDisconnected || len(events) == 0 {
			return
		}
		writeStreamHeaders()
		for _, event := range events {
			sse, err := apicompat.ResponsesEventToSSE(event)
			if err != nil {
				logger.L().Warn("openai responses chat fallback: failed to marshal stream event",
					zap.Error(err),
					zap.String("request_id", requestID),
				)
				continue
			}
			if _, err := fmt.Fprint(c.Writer, sse); err != nil {
				clientDisconnected = true
				logger.L().Debug("openai responses chat fallback: client disconnected, continuing to drain upstream for billing",
					zap.Error(err),
					zap.String("request_id", requestID),
				)
				return
			}
		}
		c.Writer.Flush()
	}

	scan := s.scanCCStream(c, resp, account, upstreamModel, "openai responses chat fallback", requestID, startTime, func(chunk *apicompat.ChatCompletionsChunk) {
		if toolTextDecoder != nil {
			chunk = toolTextDecoder.Push(chunk)
		}
		events := apicompat.ChatCompletionsChunkToResponsesEvents(chunk, state)
		s.cacheReasoningItemsFromEvents(events)
		writeEvents(events)
	})

	if scan.Err != nil {
		if len(scan.SemanticFailure) > 0 {
			scan.Err = writeNativeAnthropicSemanticFailure(c, scan.SemanticFailure, originalModel)
		}
		return &OpenAIForwardResult{
			RequestID:                     requestID,
			UpstreamHeaders:               resp.Header,
			Usage:                         scan.Usage,
			Model:                         originalModel,
			BillingModel:                  billingModel,
			UpstreamModel:                 upstreamModel,
			ReasoningEffort:               reasoningEffort,
			UpstreamResponseModel:         observedUpstreamResponseModel(c),
			UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
			ServiceTier:                   resolvedOpenAIUpstreamServiceTier(c, serviceTier),
			Stream:                        true,
			ClientDisconnect:              clientDisconnected,
			Duration:                      time.Since(startTime),
			FirstTokenMs:                  scan.FirstTokenMs,
			ImageCountUnmeasured:          true,
		}, fmt.Errorf("stream usage incomplete: %w", scan.Err)
	}
	if toolTextDecoder != nil {
		chunk, err := toolTextDecoder.Finish(state.FinishReason)
		if err != nil {
			state.UpstreamError = deepSeekToolTextError(c, requestID, err)
		} else if chunk != nil {
			events := apicompat.ChatCompletionsChunkToResponsesEvents(chunk, state)
			s.cacheReasoningItemsFromEvents(events)
			writeEvents(events)
		}
	}
	if err := state.ValidateToolCallArguments(); state.UpstreamError == nil && err != nil {
		return &OpenAIForwardResult{
			RequestID:                     requestID,
			UpstreamHeaders:               resp.Header,
			Usage:                         scan.Usage,
			Model:                         originalModel,
			BillingModel:                  billingModel,
			UpstreamModel:                 upstreamModel,
			ReasoningEffort:               reasoningEffort,
			UpstreamResponseModel:         observedUpstreamResponseModel(c),
			UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
			ServiceTier:                   resolvedOpenAIUpstreamServiceTier(c, serviceTier),
			Stream:                        true,
			ClientDisconnect:              clientDisconnected,
			Duration:                      time.Since(startTime),
			FirstTokenMs:                  scan.FirstTokenMs,
			ImageCountUnmeasured:          true,
		}, fmt.Errorf("invalid tool call arguments from upstream: %w", err)
	}

	finalEvents := apicompat.FinalizeChatCompletionsResponsesStream(state)
	protectionFailed := false
	for _, event := range finalEvents {
		if event.Type == "response.failed" {
			protectionFailed = true
			recordChatReasoningOnlyFailure(c, requestID, upstreamModel, event.Response)
		}
	}
	s.cacheReasoningItemsFromEvents(finalEvents)
	writeEvents(finalEvents)
	if !clientDisconnected {
		writeStreamHeaders()
		if _, err := fmt.Fprint(c.Writer, "data: [DONE]\n\n"); err != nil {
			clientDisconnected = true
		}
		if !clientDisconnected {
			c.Writer.Flush()
		}
	}
	if !scan.SawDone {
		logCCStreamMissingDoneSentinel("openai responses chat fallback", requestID)
	}
	if !scan.SawDone || clientDisconnected || protectionFailed {
		scan.Usage.CacheReadKnown = false
	}

	return &OpenAIForwardResult{
		RequestID:                     requestID,
		UpstreamHeaders:               resp.Header,
		Usage:                         scan.Usage,
		Model:                         originalModel,
		BillingModel:                  billingModel,
		UpstreamModel:                 upstreamModel,
		ReasoningEffort:               reasoningEffort,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
		ServiceTier:                   resolvedOpenAIUpstreamServiceTier(c, serviceTier),
		Stream:                        true,
		ClientDisconnect:              clientDisconnected,
		Duration:                      time.Since(startTime),
		FirstTokenMs:                  scan.FirstTokenMs,
		ImageCountUnmeasured:          true,
	}, nil
}

func recordChatReasoningOnlyFailure(c *gin.Context, requestID, model string, response *apicompat.ResponsesResponse) {
	if response == nil || response.Error == nil || response.Error.Code != "upstream_reasoning_only" {
		return
	}
	setOpsUpstreamError(c, http.StatusOK, response.Error.Code, response.Error.Message)
	logger.L().Warn("openai.responses_reasoning_only",
		zap.String("request_id", requestID), zap.String("upstream_model", model),
		zap.String("error_code", response.Error.Code))
}

// responsesReasoningCacheTTL 是 reasoning 缓存（按 reasoning item id）的过期时间。
// Codex 会话可能跨多天恢复历史，取 7 天。
const responsesReasoningCacheTTL = 7 * 24 * time.Hour

// reasoningContentByID 按 reasoning item id 回查缓存的 reasoning 全文，供
// Responses→CC 桥接在客户端不回传明文 summary（encrypted-only reasoning
// item）时回注 reasoning_content。任何失败都 fail-open 返回 ""（维持桥接原
// 行为），因为缓存只是优化而非正确性前提。
func (s *OpenAIGatewayService) reasoningContentByID(itemID string) string {
	if s == nil || s.cache == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	content, err := s.cache.GetReasoningContent(ctx, itemID)
	if err != nil {
		return ""
	}
	return content
}

// recacheReasoningItemsFromInput 把请求历史里带明文 summary 的 reasoning item
// 重新写入缓存（best-effort）。Codex 多数时候会原样回传明文 summary，借机
// 刷新 TTL 并自愈 Redis 被 flush / 跨实例漂移造成的缓存缺失。
func (s *OpenAIGatewayService) recacheReasoningItemsFromInput(inputRaw json.RawMessage) {
	if s == nil || s.cache == nil {
		return
	}
	inputRaw = bytes.TrimSpace(inputRaw)
	if len(inputRaw) == 0 || inputRaw[0] != '[' {
		return
	}
	var items []json.RawMessage
	if err := json.Unmarshal(inputRaw, &items); err != nil {
		return
	}
	for _, raw := range items {
		id, text, ok := apicompat.ExtractResponsesReasoningItem(raw)
		if !ok || id == "" || text == "" {
			continue
		}
		s.setReasoningContent(id, text)
	}
}

// cacheReasoningItemsFromEvents 从 Responses 流事件里提取完成的 reasoning
// item 写入缓存（覆盖一个流中的多个 reasoning item）。
func (s *OpenAIGatewayService) cacheReasoningItemsFromEvents(events []apicompat.ResponsesStreamEvent) {
	for _, event := range events {
		if event.Type != "response.output_item.done" || event.Item == nil {
			continue
		}
		s.cacheReasoningItem(event.Item)
	}
}

// cacheReasoningItemsFromOutput 从非流式 Responses 响应的 output 里提取
// reasoning item 写入缓存。
func (s *OpenAIGatewayService) cacheReasoningItemsFromOutput(output []apicompat.ResponsesOutput) {
	for i := range output {
		s.cacheReasoningItem(&output[i])
	}
}

func (s *OpenAIGatewayService) cacheReasoningItem(item *apicompat.ResponsesOutput) {
	if item == nil || item.Type != "reasoning" || item.ID == "" {
		return
	}
	var parts []string
	for _, sum := range item.Summary {
		if t := strings.TrimSpace(sum.Text); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return
	}
	s.setReasoningContent(item.ID, strings.Join(parts, "\n"))
}

// setReasoningContent 写入缓存，使用 detached ctx：客户端断连后仍在 drain
// 上游流（计费需要），此时的 reasoning 也是后续轮次回注所依赖的，不能随
// 请求 ctx 一起取消。失败仅记日志，不影响转发。
func (s *OpenAIGatewayService) setReasoningContent(itemID, content string) {
	if s == nil || s.cache == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.cache.SetReasoningContent(ctx, itemID, content, responsesReasoningCacheTTL); err != nil {
		logger.L().Warn("openai responses chat fallback: cache reasoning content failed",
			zap.Error(err),
			zap.String("item_id", itemID),
		)
	}
}

// stripDeepSeekUnsupportedChatResponseFormat 剔除 DeepSeek /chat/completions 不接受的
// response_format。Responses 的 text.format=json_schema 经 chat 桥会被原样转成
// response_format:{"type":"json_schema"}，而 DeepSeek 会直接 400
// （This response_format type is unavailable now）。DeepSeek 接受 text 与 json_object，
// 仅 json_schema 需移除；移除后模型退回纯文本输出，Codex 不依赖结构化输出即可继续。
func stripDeepSeekUnsupportedChatResponseFormat(account *Account, chatBody []byte) []byte {
	if !isDeepSeekSemanticsChatUpstream(account, gjson.GetBytes(chatBody, "model").String()) {
		return chatBody
	}
	if strings.TrimSpace(gjson.GetBytes(chatBody, "response_format.type").String()) != "json_schema" {
		return chatBody
	}
	updated, err := sjson.DeleteBytes(chatBody, "response_format")
	if err != nil {
		return chatBody
	}
	return updated
}

// isDeepSeekSemanticsChatUpstream reports whether the outbound chat request targets DeepSeek semantics.
func isDeepSeekSemanticsChatUpstream(account *Account, upstreamModel string) bool {
	if account == nil {
		return false
	}
	if account.Platform == PlatformDeepseek {
		return true
	}
	if isDeepSeekAPIHost(account.GetOpenAIBaseURL()) {
		return true
	}
	return isDeepSeekModelName(upstreamModel)
}

// deepSeekChatTemperatureMax 是 DeepSeek 系上游 temperature 的出站钳制上限。
// DeepSeek 官方 API 接受 [0, 2]，但百炼（dashscope）对 ≥ 2 的值回 400
// "'temperature' must be Float"（文案误导，实为越界而非类型），负值同样被拒。
// 钳到 1.99：与 2 的采样行为差异可忽略，换来百炼承载账号不再吃 400。
const deepSeekChatTemperatureMax = 1.99

// clampDeepSeekChatTemperature 把 temperature 钳进 DeepSeek 系上游接受的范围
// [0, deepSeekChatTemperatureMax]。判定与 requiresDeepSeekChatReasoning 同源
// （官方 DeepSeek API / platform=deepseek / OpenCode Zen 的 deepseek-* 模型），
// 不命中的上游原样返回（字节不变）；temperature 缺省或非数字时同样不动。
func clampDeepSeekChatTemperature(account *Account, body []byte) []byte {
	if !requiresDeepSeekChatReasoning(account, body) {
		return body
	}
	temperature := gjson.GetBytes(body, "temperature")
	if temperature.Type != gjson.Number {
		return body
	}
	value := temperature.Float()
	clamped := value
	if value < 0 {
		clamped = 0
	} else if value >= 2 {
		clamped = deepSeekChatTemperatureMax
	}
	if clamped == value {
		return body
	}
	if updated, err := sjson.SetBytes(body, "temperature", clamped); err == nil {
		return updated
	}
	return body
}

// deepSeekChatReasoningPlaceholderText 是 Chat Completions 侧 thinking-mode
// 占位明文。必须是单个空格：DeepSeek 拒绝空串，非空即可通过；LiteLLM 同样注入
// 单个空格。
const deepSeekChatReasoningPlaceholderText = " "

// targetsOpenCodeZenUpstream 报告该账号上游是否是官方 OpenCode Zen / Go 网关。
// platform=opencode_go 直接命中；其他平台按 base_url 主机判定，覆盖用 API Key
// 直接把 openai 平台账号指向 opencode.ai 的接入方式。
func targetsOpenCodeZenUpstream(account *Account) bool {
	if account == nil {
		return false
	}
	if account.IsOpenCodeGo() {
		return true
	}
	return isOfficialOpenCodeHost(account.GetOpenAIBaseURL())
}

// isDeepSeekCatalogModel 判定（剥掉 opencode 前缀后的）模型 ID 是否属于
// DeepSeek 系列，例如 deepseek-v4-flash / deepseek-v4.1-flash / deepseek-chat。
func isDeepSeekCatalogModel(model string) bool {
	return strings.HasPrefix(normalizeOpenCodeGoModelID(model), "deepseek")
}

// requiresDeepSeekChatReasoning 报告该 Chat Completions 请求的上游是否按
// DeepSeek thinking mode 语义校验 reasoning_content。
//
// 保留 fork 按实际出站模型识别 DeepSeek 聚合网关的兼容路径，同时为官方
// OpenCode Zen / Go 的带前缀 DeepSeek 模型补充识别。
func requiresDeepSeekChatReasoning(account *Account, body []byte) bool {
	// Mistral rejects unknown message fields such as reasoning_content (HTTP 422).
	// DeepSeek-named models mapped onto platform=mistral must not get DeepSeek
	// thinking-mode placeholders reinjected after normalizeMistralChatRequest.
	if account != nil && account.Platform == PlatformMistral {
		return false
	}
	if isDeepSeekSemanticsChatUpstream(account, gjson.GetBytes(body, "model").String()) {
		return true
	}
	if !targetsOpenCodeZenUpstream(account) {
		return false
	}
	return isDeepSeekCatalogModel(gjson.GetBytes(body, "model").String())
}

// stripDisallowedMistralChatMessageExtras removes DeepSeek-only assistant extras
// that Mistral Chat Completions rejects with 422 "Extra inputs are not permitted".
// Real thinking text is converted earlier by normalizeMistralChatRequest; this
// last-mile pass only deletes leftover fields (including placeholders reinjected
// for DeepSeek-named models). Other platforms are unchanged.
func stripDisallowedMistralChatMessageExtras(account *Account, body []byte) []byte {
	if account == nil || account.Platform != PlatformMistral || len(body) == 0 {
		return body
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return body
	}
	items := messages.Array()
	updated := make([]json.RawMessage, 0, len(items))
	changed := false
	for _, message := range items {
		raw := []byte(message.Raw)
		for _, field := range []string{"reasoning_content", "reasoning_details"} {
			if !message.Get(field).Exists() {
				continue
			}
			next, err := sjson.DeleteBytes(raw, field)
			if err != nil {
				return body
			}
			raw = next
			changed = true
		}
		updated = append(updated, raw)
	}
	if !changed {
		return body
	}
	// Each message is scanned locally; replace the entire array once to avoid
	// repeatedly scanning and copying the full request for every message.
	cleaned, err := json.Marshal(updated)
	if err != nil {
		return body
	}
	out, err := sjson.SetRawBytes(body, "messages", cleaned)
	if err != nil {
		return body
	}
	return out
}

// ensureDeepSeekChatReasoningPlaceholders 给缺 reasoning_content 的 assistant
// 消息补单个空格占位。DeepSeek thinking mode 要求历史里每条产生过思维的
// assistant 消息都回传该字段，否则 400
// "The `reasoning_content` in the thinking mode must be passed back to the API"。
//
// 桥接会从 summary / 缓存回注真实明文；这里只填仍为空的缺口，不覆盖已有内容。
// 判定见 requiresDeepSeekChatReasoning，不命中的上游原样返回（字节不变）。
func ensureDeepSeekChatReasoningPlaceholders(account *Account, body []byte) []byte {
	if len(body) == 0 || !requiresDeepSeekChatReasoning(account, body) || !gjson.ValidBytes(body) {
		return body
	}
	messages := parseRawJSONView(body).Get("messages")
	if !messages.IsArray() {
		return body
	}
	var edits []jsonObjectStringFieldEdit
	var indexes []int
	idx := 0
	messages.ForEach(func(_, msg gjson.Result) bool {
		i := idx
		idx++
		if strings.TrimSpace(msg.Get("role").String()) != "assistant" {
			return true
		}
		if msg.Get("reasoning_content").String() != "" {
			return true
		}
		edits = append(edits, jsonObjectStringFieldEdit{object: msg, value: deepSeekChatReasoningPlaceholderText})
		indexes = append(indexes, i)
		return true
	})
	if len(edits) == 0 {
		return body
	}
	if updated, ok := setStringFieldInJSONObjects(body, "reasoning_content", edits); ok {
		return updated
	}
	// 无法可靠定位时逐条改写（输出相同，只是每条都复制一次请求体）。
	updated := body
	for _, i := range indexes {
		next, err := sjson.SetBytes(updated, "messages."+strconv.Itoa(i)+".reasoning_content", deepSeekChatReasoningPlaceholderText)
		if err != nil {
			return body
		}
		updated = next
	}
	return updated
}

// Never include upstream markup, arguments, or credentials in protocol errors.
func deepSeekToolTextError(c *gin.Context, requestID string, err error) *apicompat.ResponsesError {
	const code = "upstream_tool_protocol_error"
	const message = "DeepSeek returned malformed text tool calls; no text tool call was executed. Retry with a fresh turn."
	setOpsUpstreamError(c, http.StatusOK, code, message)
	logger.L().Warn("openai.responses_tool_protocol_error", zap.String("request_id", requestID), zap.Error(err))
	return &apicompat.ResponsesError{Code: code, Message: message}
}
