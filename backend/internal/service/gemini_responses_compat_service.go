package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type geminiOpenAIProtocol int

const (
	geminiOpenAIProtocolChatCompletions geminiOpenAIProtocol = iota
	geminiOpenAIProtocolResponses
)

type geminiOpenAIForwardOptions struct {
	toolChoice         json.RawMessage
	protocol           geminiOpenAIProtocol
	responseFormat     json.RawMessage
	includeUsage       bool
	clientToolMapping  apicompat.ResponsesClientToolMapping
	storeResponseState bool
	resolvedInputItems []json.RawMessage
}

// ForwardAsResponses serves OpenAI Responses API clients through Gemini native
// accounts (/v1beta generateContent / streamGenerateContent, Code Assist OAuth,
// or Vertex AI). When store is enabled (default true), it caches conversation
// state by response ID so subsequent turns with previous_response_id replay
// history against stateless Gemini upstreams.
func (s *GeminiMessagesCompatService) ForwardAsResponses(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
) (*ForwardResult, error) {
	if !geminiResponsesAccountAllowed(ctx, account) {
		return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "previous_response_not_found", "previous_response_id", "Previous response owner is unavailable")
	}
	account = account.withUpstreamRoute(ctx, APIProtocolResponses, gjson.GetBytes(body, "model").String(), false)
	if account.UsesGeminiUpstreamBridge() {
		return s.forwardGeminiCompatible(ctx, c, account, body, APIProtocolResponses)
	}
	ctx = context.WithValue(ctx, geminiResponsesServingAccountKey{}, account.ID)
	if err := account.ValidateInitialProxy(); err != nil {
		return nil, err
	}
	if !accountAllowedByAPIKeyGroup(ctx, account) {
		return nil, ErrAPIKeyPrimaryGroupRequired
	}
	if err := CheckUpstreamModeration(ctx, c, account); err != nil {
		return nil, err
	}
	body = filterDeepSeekRequest(body, account)
	startTime := time.Now()

	normalizedBody, normalized, err := normalizeResponsesLegacyIngress(body, legacyResponsesIngressOptions{})
	if err != nil {
		return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "", "", err.Error())
	}
	if normalized {
		body = normalizedBody
	}

	resolvedBody, resolvedInputItems, shouldStore, prevID, err := s.resolveGeminiResponsesPreviousHistory(ctx, c, body)
	if err != nil {
		if errors.Is(err, ErrGeminiResponsesStateNotFound) {
			return nil, s.writeGeminiResponsesError(
				c,
				http.StatusBadRequest,
				"invalid_request_error",
				"previous_response_not_found",
				"previous_response_id",
				fmt.Sprintf("Previous response with id %q not found.", prevID),
			)
		}
		if prevID != "" {
			return nil, s.writeGeminiResponsesError(c, http.StatusServiceUnavailable, "api_error", "server_error", "", "Failed to load previous response state")
		}
		return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "", "", err.Error())
	}

	// Keep a pool history's key restriction when its continuation is served
	// through a native Gemini group; changing entry points cannot loosen it.
	if prevID != "" {
		stored, stateErr := s.loadGeminiResponsesState(ctx, c, prevID)
		if stateErr != nil {
			return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "previous_response_not_found", "previous_response_id", "Previous response state is unavailable")
		}
		ctx = context.WithValue(ctx, geminiResponsesStrictAPIKeyContextKey{}, stored.StrictAPIKey)
	}
	adaptedBody, clientToolMapping, err := adaptResponsesClientToolsForAnthropic(resolvedBody)
	if err != nil {
		return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "", "", err.Error())
	}

	var responsesReq apicompat.ResponsesRequest
	if err := json.Unmarshal(adaptedBody, &responsesReq); err != nil {
		return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "", "", "Failed to parse request body")
	}
	if strings.TrimSpace(responsesReq.Model) == "" {
		return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "", "model", "model is required")
	}

	originalModel := responsesReq.Model
	clientStream := responsesReq.Stream

	anthropicReq, err := apicompat.ResponsesToAnthropicRequest(&responsesReq)
	if err != nil {
		return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "", "", err.Error())
	}
	anthropicReq.Stream = clientStream

	claudeBody, err := json.Marshal(anthropicReq)
	if err != nil {
		return nil, fmt.Errorf("marshal responses compat request: %w", err)
	}

	var responseFormat json.RawMessage
	if responsesReq.Text != nil && len(responsesReq.Text.Format) > 0 {
		responseFormat = responsesReq.Text.Format
	}

	return s.forwardClaudeBodyAsOpenAI(ctx, c, account, claudeBody, originalModel, clientStream, startTime, geminiOpenAIForwardOptions{
		protocol:           geminiOpenAIProtocolResponses,
		responseFormat:     responseFormat,
		clientToolMapping:  clientToolMapping,
		toolChoice:         responsesReq.ToolChoice,
		storeResponseState: shouldStore,
		resolvedInputItems: resolvedInputItems,
	})
}

func geminiResponseToResponses(
	geminiResp map[string]any,
	originalModel string,
	rawData []byte,
	usageOverride *ClaudeUsage,
) (*apicompat.ResponsesResponse, *ClaudeUsage, error) {
	if err := validateGeminiResponsesResult(geminiResp); err != nil {
		return nil, nil, err
	}
	claudeRespMap, usage := convertGeminiToClaudeMessage(geminiResp, originalModel, rawData, true)
	if usageOverride != nil && (usageOverride.InputTokens > 0 || usageOverride.OutputTokens > 0 || usageOverride.CacheReadInputTokens > 0) {
		usage = usageOverride
		if usageMap, ok := claudeRespMap["usage"].(map[string]any); ok {
			usageMap["input_tokens"] = usage.InputTokens
			usageMap["output_tokens"] = usage.OutputTokens
			if usage.CacheReadInputTokens > 0 {
				usageMap["cache_read_input_tokens"] = usage.CacheReadInputTokens
			}
		}
	}

	claudeBytes, err := json.Marshal(claudeRespMap)
	if err != nil {
		return nil, nil, err
	}
	var anthropicResp apicompat.AnthropicResponse
	if err := json.Unmarshal(claudeBytes, &anthropicResp); err != nil {
		return nil, nil, err
	}
	responsesResp := apicompat.AnthropicToResponsesResponse(&anthropicResp)

	if groundingInfo := extractGeminiGroundingMetadata(geminiResp); groundingInfo != nil {
		var fullText strings.Builder
		for _, item := range responsesResp.Output {
			if item.Type != "message" {
				continue
			}
			for _, part := range item.Content {
				if part.Type == "output_text" && !strings.HasPrefix(part.Text, "![image](data:") {
					_, _ = fullText.WriteString(part.Text)
				}
			}
		}
		if annotations := geminiGroundingToResponsesAnnotations(groundingInfo, fullText.String()); len(annotations) > 0 {
			attached := false
			for i := range responsesResp.Output {
				if responsesResp.Output[i].Type != "message" {
					continue
				}
				for j := range responsesResp.Output[i].Content {
					part := &responsesResp.Output[i].Content[j]
					if part.Type == "output_text" && !strings.HasPrefix(part.Text, "![image](data:") {
						part.Annotations = annotations
						attached = true
						break
					}
				}
				if attached {
					break
				}
			}
		}
		if wsItems := geminiGroundingToResponsesWebSearchItems(groundingInfo); len(wsItems) > 0 {
			responsesResp.Output = append(wsItems, responsesResp.Output...)
		}
	}

	return responsesResp, usage, nil
}

func (s *GeminiMessagesCompatService) writeGeminiResponsesJSON(
	ctx context.Context,
	c *gin.Context,
	responsesResp *apicompat.ResponsesResponse,
	opts geminiOpenAIForwardOptions,
) error {
	respBytes, err := json.Marshal(responsesResp)
	if err != nil {
		return s.writeGeminiResponsesError(c, http.StatusBadGateway, "upstream_error", "upstream_error", "", "Failed to marshal response")
	}
	if restored, changed, restoreErr := apicompat.RestoreResponsesClientToolPayload(respBytes, opts.clientToolMapping); restoreErr == nil && changed {
		respBytes = restored
		if opts.storeResponseState {
			var restoredResp apicompat.ResponsesResponse
			if json.Unmarshal(respBytes, &restoredResp) == nil {
				responsesResp = &restoredResp
			}
		}
	}
	if opts.storeResponseState && responsesResp != nil {
		s.saveGeminiResponsesState(ctx, c, responsesResp.ID, opts.resolvedInputItems, responsesResp.Output)
	}
	c.Data(http.StatusOK, "application/json", respBytes)
	return nil
}

func (s *GeminiMessagesCompatService) writeGeminiResponsesError(c *gin.Context, status int, errType, code, param, message string) error {
	if c.Writer.Written() && strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream") {
		err := fmt.Errorf("%s", message)
		state := apicompat.NewAnthropicEventToResponsesState()
		writeAnthropicCompatResponsesStreamFailure(c, state, apicompat.NewResponsesClientToolStreamRestorer(apicompat.ResponsesClientToolMapping{}), &anthropicCompatStreamFailure{err: err, errType: errType, message: message})
		return err
	}
	MarkResponseCommitted(c)
	errBody := gin.H{
		"type":    errType,
		"message": message,
	}
	if code != "" {
		errBody["code"] = code
	} else if errType != "" {
		errBody["code"] = errType
	}
	if param != "" {
		errBody["param"] = param
	}
	c.JSON(status, gin.H{
		"error": errBody,
	})
	return fmt.Errorf("%s", message)
}

func applyGeminiResponsesToolChoice(body []byte, raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return body, nil
	}
	choice := gjson.ParseBytes(raw)
	mode, name := "", ""
	if choice.Type == gjson.String {
		switch choice.String() {
		case "auto":
			mode = "AUTO"
		case "none":
			mode = "NONE"
		case "required":
			mode = "ANY"
		}
	} else if choice.IsObject() && choice.Get("type").String() == "function" {
		name = choice.Get("name").String()
		if name == "" {
			name = choice.Get("function.name").String()
		}
		if name != "" {
			mode = "ANY"
		}
	}
	if mode == "" {
		return nil, fmt.Errorf("unsupported tool_choice for Gemini Responses")
	}
	declared, found := 0, false
	for _, tool := range gjson.GetBytes(body, "tools").Array() {
		for _, function := range tool.Get("functionDeclarations").Array() {
			declared++
			found = found || function.Get("name").String() == name
		}
	}
	if mode == "ANY" && (declared == 0 || name != "" && !found) {
		return nil, fmt.Errorf("tool_choice requires a declared function")
	}
	config := map[string]any{"mode": mode}
	if name != "" {
		config["allowedFunctionNames"] = []string{name}
	}
	return sjson.SetBytes(body, "toolConfig.functionCallingConfig", config)
}

func validateGeminiResponsesResult(upstream map[string]any) error {
	if upstream["error"] != nil || extractGeminiFinishReason(upstream) == "" {
		return fmt.Errorf("gemini response has no valid completion result")
	}
	return nil
}
