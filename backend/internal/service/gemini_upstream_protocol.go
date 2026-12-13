package service

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const APIProtocolGemini = "gemini"

// GeminiUpstreamProtocol keeps legacy API keys, OAuth and Vertex on the native
// transport. The protocol changes only the wire format, never account identity.
func (a *Account) GeminiUpstreamProtocol() string {
	if a == nil || a.Platform != PlatformGemini || a.Type != AccountTypeAPIKey {
		return APIProtocolGemini
	}
	protocol := strings.TrimSpace(a.GetCredential("api_protocol"))
	if protocol == "" {
		return APIProtocolGemini
	}
	return protocol
}

func (a *Account) UsesGeminiUpstreamBridge() bool {
	return a != nil && a.Platform == PlatformGemini && a.Type == AccountTypeAPIKey && a.GeminiUpstreamProtocol() != APIProtocolGemini
}

func ValidateGeminiUpstreamProtocol(platform, accountType string, credentials map[string]any) error {
	if platform != PlatformGemini {
		return nil
	}
	raw, exists := credentials["api_protocol"]
	if !exists || raw == nil {
		return nil
	}
	protocol, ok := raw.(string)
	if !ok {
		return infraerrors.BadRequest("INVALID_GEMINI_UPSTREAM_PROTOCOL", "api_protocol must be a string")
	}
	protocol = strings.TrimSpace(protocol)
	if protocol == "" || protocol == APIProtocolGemini {
		return nil
	}
	if accountType != AccountTypeAPIKey {
		return infraerrors.BadRequest("INVALID_GEMINI_UPSTREAM_PROTOCOL", "Non-native Gemini upstream protocols require an API key account")
	}
	switch protocol {
	case APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic, APIProtocolAdaptive:
	default:
		return infraerrors.BadRequest("INVALID_GEMINI_UPSTREAM_PROTOCOL", "Gemini upstream protocol must be gemini, chat_completions, responses, anthropic or adaptive")
	}
	bases := []string{}
	if protocol == APIProtocolAdaptive {
		values, ok := credentials["api_base_urls"].(map[string]any)
		if !ok {
			return infraerrors.BadRequest("INVALID_GEMINI_UPSTREAM_BASE_URL", "Automatic Gemini upstream selection requires api_base_urls")
		}
		for key, rawBase := range values {
			switch key {
			case APIProtocolGemini, APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic:
			default:
				return infraerrors.BadRequest("INVALID_GEMINI_UPSTREAM_BASE_URL", "Unknown Gemini upstream protocol address")
			}
			base, ok := rawBase.(string)
			if !ok {
				return infraerrors.BadRequest("INVALID_GEMINI_UPSTREAM_BASE_URL", "Protocol addresses must be strings")
			}
			if strings.TrimSpace(base) != "" {
				bases = append(bases, base)
			}
		}
	} else {
		base, _ := credentials["base_url"].(string)
		bases = append(bases, base)
	}
	if len(bases) == 0 {
		return infraerrors.BadRequest("INVALID_GEMINI_UPSTREAM_BASE_URL", "Configure at least one upstream protocol address")
	}
	for _, base := range bases {
		u, err := url.Parse(strings.TrimSpace(base))
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return infraerrors.BadRequest("INVALID_GEMINI_UPSTREAM_BASE_URL", "A custom HTTP(S) base URL without credentials, query or fragment is required for a non-native Gemini upstream")
		}
	}
	return nil
}

// Like DeepSeek, adaptive prefers the inbound protocol when an endpoint is
// configured. Missing endpoints are never inferred from a supplier's domain.
func (a *Account) geminiProtocolBaseURL(protocol string) string {
	if a.GeminiUpstreamProtocol() != APIProtocolAdaptive {
		return strings.TrimSpace(a.GetCredential("base_url"))
	}
	values, _ := a.Credentials["api_base_urls"].(map[string]any)
	base, _ := values[protocol].(string)
	return strings.TrimSpace(base)
}

func (a *Account) resolveGeminiUpstreamProtocol(inbound string) string {
	if protocol := a.GeminiUpstreamProtocol(); protocol != APIProtocolAdaptive {
		return protocol
	}
	if a.geminiProtocolBaseURL(inbound) != "" {
		return inbound
	}
	for _, protocol := range []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic, APIProtocolGemini} {
		if a.geminiProtocolBaseURL(protocol) != "" {
			return protocol
		}
	}
	return ""
}

func (a *Account) geminiNativeTransportView() *Account {
	view := *a
	view.Credentials = maps.Clone(a.Credentials)
	view.Credentials["api_protocol"] = APIProtocolGemini
	view.Credentials["base_url"] = a.geminiProtocolBaseURL(APIProtocolGemini)
	return &view
}

func (s *GeminiMessagesCompatService) forwardGeminiCompatible(ctx context.Context, c *gin.Context, account *Account, body []byte, inbound string) (*ForwardResult, error) {
	if err := ValidateGeminiUpstreamProtocol(account.Platform, account.Type, account.Credentials); err != nil {
		return nil, err
	}
	if err := account.ValidateInitialProxy(); err != nil {
		return nil, err
	}
	if !accountAllowedByAPIKeyGroup(ctx, account) {
		return nil, ErrAPIKeyPrimaryGroupRequired
	}
	if account.resolveGeminiUpstreamProtocol(inbound) == APIProtocolGemini {
		native := account.geminiNativeTransportView()
		switch inbound {
		case APIProtocolChatCompletions:
			return s.ForwardAsChatCompletions(ctx, c, native, body)
		case APIProtocolResponses:
			return s.ForwardAsResponses(ctx, c, native, body)
		case APIProtocolAnthropic:
			return s.Forward(ctx, c, native, body)
		}
	}

	if inbound == APIProtocolResponses && (gjson.GetBytes(body, "previous_response_id").String() != "" || gjson.GetBytes(body, "conversation").Exists()) {
		return nil, s.writeGeminiResponsesError(c, http.StatusBadRequest, "invalid_request_error", "unsupported_parameter", "previous_response_id", "Gemini compatible upstreams require full conversation history; previous_response_id and conversation are not supported")
	}
	if s.upstreamBridge == nil {
		return nil, fmt.Errorf("gemini upstream protocol bridge is not configured")
	}
	var result *OpenAIForwardResult
	var err error
	switch inbound {
	case APIProtocolChatCompletions:
		result, err = s.upstreamBridge.ForwardAsChatCompletions(ctx, c, account, body, "", "")
	case APIProtocolAnthropic:
		result, err = s.upstreamBridge.ForwardAsAnthropic(ctx, c, account, body, "", "")
	case APIProtocolResponses:
		result, err = s.upstreamBridge.Forward(ctx, c, account, body)
	default:
		return nil, fmt.Errorf("unsupported Gemini bridge inbound protocol")
	}
	adapted := AdaptOpenAIForwardResult(result)
	if adapted != nil {
		// OpenAI reports total prompt tokens; Gemini/Claude billing expects only
		// uncached input alongside the separate cache counters.
		adapted.Usage.InputTokens = max(0, result.Usage.InputTokens-result.Usage.CacheReadInputTokens-result.Usage.CacheCreationInputTokens)
		adapted.Usage.CacheCreation5mTokens = result.Usage.CacheCreation5mTokens
		adapted.Usage.CacheCreation1hTokens = result.Usage.CacheCreation1hTokens
		adapted.UsageUnavailable = result.UsageUnavailable || result.SLAExcluded
	}
	return adapted, err
}

func (s *GeminiMessagesCompatService) forwardGeminiNativeViaCompatible(ctx context.Context, c *gin.Context, account *Account, model, action string, stream bool, body []byte) (*ForwardResult, error) {
	if action != "generateContent" && action != "streamGenerateContent" && action != "countTokens" {
		return nil, s.writeGoogleError(c, http.StatusNotFound, "Unsupported action: "+action)
	}
	if err := ValidateGeminiUpstreamProtocol(account.Platform, account.Type, account.Credentials); err != nil {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, err.Error())
	}
	if !accountAllowedByAPIKeyGroup(ctx, account) {
		return nil, ErrAPIKeyPrimaryGroupRequired
	}
	if account.resolveGeminiUpstreamProtocol(APIProtocolGemini) == APIProtocolGemini {
		return s.ForwardNative(ctx, c, account.geminiNativeTransportView(), model, action, stream, body)
	}
	// safetySettings has no equivalent on compatible upstreams; drop it
	// instead of rejecting, since clients that mimic the official API send
	// it by default and the upstream applies its own safety policy.
	for _, key := range []string{"safetySettings", "safety_settings"} {
		if stripped, err := sjson.DeleteBytes(body, key); err == nil {
			body = stripped
		}
	}
	// Native hosted tools and cache resources have no equivalent contract on
	// these upstreams. Reject them before a request can be sent or billed.
	for _, key := range []string{"cachedContent", "cached_content"} {
		if value := gjson.GetBytes(body, key); value.Exists() && value.Raw != "[]" && value.Raw != "null" && value.String() != "" {
			return nil, s.writeGoogleError(c, http.StatusBadRequest, key+" requires a Gemini native upstream")
		}
	}
	for _, tool := range gjson.GetBytes(body, "tools").Array() {
		unsupported := false
		tool.ForEach(func(key, _ gjson.Result) bool {
			if key.String() != "functionDeclarations" && key.String() != "function_declarations" {
				unsupported = true
			}
			return !unsupported
		})
		if unsupported {
			return nil, s.writeGoogleError(c, http.StatusBadRequest, "Google-hosted tools require a Gemini native upstream")
		}
	}
	for _, content := range gjson.GetBytes(body, "contents").Array() {
		for _, part := range content.Get("parts").Array() {
			for _, key := range []string{"fileData", "file_data", "executableCode", "executable_code", "codeExecutionResult", "code_execution_result"} {
				if part.Get(key).Exists() {
					return nil, s.writeGoogleError(c, http.StatusBadRequest, key+" is not supported by the Gemini upstream bridge")
				}
			}
			for _, key := range []string{"inlineData", "inline_data"} {
				data := part.Get(key)
				mime := data.Get("mimeType").String()
				if mime == "" {
					mime = data.Get("mime_type").String()
				}
				if data.Exists() && !strings.HasPrefix(strings.ToLower(mime), "image/") {
					return nil, s.writeGoogleError(c, http.StatusBadRequest, "Only inline image input is supported by the Gemini upstream bridge")
				}
			}
		}
	}
	for _, key := range []string{"generationConfig.responseModalities", "generation_config.response_modalities"} {
		for _, modality := range gjson.GetBytes(body, key).Array() {
			if !strings.EqualFold(modality.String(), "TEXT") {
				return nil, s.writeGoogleError(c, http.StatusBadRequest, "Generated image/audio output requires a Gemini native upstream")
			}
		}
	}
	chatBody, err := apicompat.GeminiGenerateContentToChatCompletions(model, body, stream)
	if err != nil {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, err.Error())
	}
	if action == "countTokens" {
		tokens, characters := apicompat.EstimateGeminiTotalTokens(body)
		c.JSON(http.StatusOK, gin.H{"totalTokens": tokens, "totalBillableCharacters": characters})
		return &ForwardResult{Model: model, UsageUnavailable: true}, nil
	}
	writer := NewGeminiChatResponseWriter(c.Writer, model)
	previousWriter := c.Writer
	c.Writer = writer
	requestmodel.ResetRequestBody(c.Request, chatBody)
	defer func() { c.Writer = previousWriter; requestmodel.ResetRequestBody(c.Request, body) }()
	result, err := s.forwardGeminiCompatible(ctx, c, account, chatBody, APIProtocolChatCompletions)
	writer.Finish()
	if err == nil {
		err = writer.Err()
	}
	return result, err
}
