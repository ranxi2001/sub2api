package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/gin-gonic/gin"
)

// pelicanClaudeMaxTokens leaves room for thinking plus a complete HTML answer.
// Thinking counts toward max_tokens and cannot be turned off on Claude Opus 5.5,
// so the connection probe's 1024 tokens could run out before any text. 32000 fits
// the output limit of every Claude 4 and later model.
const (
	pelicanClaudeMaxTokens             = 32000
	pelicanClaudeChatExtendedMaxTokens = 64000
	pelicanClaude35MaxTokens           = 8192
	pelicanClaude30MaxTokens           = 4096
)

type pelicanTestContextKey struct{}

type pelicanTestOptions struct {
	// Runtime-only evidence from the actual own-credential upstream response.
	directOAuth401        *bool
	directOAuthRevoked401 *bool
	nativeOAuthTransport  *bool
	qualityBatch          *QualityBatchEvidence
	prompt                string
	reasoningEffort       string
	testChannel           string
	observeOnly           bool
	nonPelicanProbe       bool
}

func withPelicanTestOptions(ctx context.Context, options pelicanTestOptions) context.Context {
	ctx = context.WithValue(ctx, qualityProbeContextKey{}, true)
	return context.WithValue(ctx, pelicanTestContextKey{}, options)
}

func pelicanTestOptionsFromContext(ctx context.Context) (pelicanTestOptions, bool) {
	options, ok := ctx.Value(pelicanTestContextKey{}).(pelicanTestOptions)
	return options, ok
}

// Record the chosen test path and mapped target, never credentials or URLs.
func recordQualityBatchRoute(c *gin.Context, account *Account, model, route string) {
	options, ok := pelicanTestOptionsFromContext(c.Request.Context())
	if ok && options.qualityBatch != nil {
		options.qualityBatch.Route = route
		options.qualityBatch.MappedModel = account.GetMappedModel(model)
	}
}

func isQualityObservation(ctx context.Context) bool {
	if isControlledExperiment(ctx) {
		return true
	}
	options, _ := pelicanTestOptionsFromContext(ctx)
	return options.observeOnly
}

// TestPelicanAccountConnection is the dedicated account test path for the
// Pelican UI. The existing /test endpoint deliberately keeps its historical
// probe payload; only this endpoint opts into the user prompt and reasoning.
func (s *AccountTestService) TestPelicanAccountConnection(c *gin.Context, accountID int64, modelID, prompt, reasoningEffort string) error {
	options, _ := pelicanTestOptionsFromContext(c.Request.Context())
	options.prompt = strings.TrimSpace(prompt)
	options.reasoningEffort = normalizePelicanReasoningEffort(reasoningEffort)
	ctx := withPelicanTestOptions(c.Request.Context(), options)
	c.Request = c.Request.WithContext(ctx)
	return s.TestAccountConnection(c, accountID, modelID, options.prompt, AccountTestModeDefault)
}

func normalizePelicanReasoningEffort(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func pelicanTestRequested(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	_, ok := pelicanTestOptionsFromContext(c.Request.Context())
	return ok
}

func isPelicanBenchmarkRun(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	options, ok := pelicanTestOptionsFromContext(ctx)
	if !ok || options.observeOnly || options.nonPelicanProbe {
		return false
	}
	if isQualityObservation(ctx) || modelTraceRequested(ctx) || isCialloRequest(ctx) ||
		lowCostProbe(ctx) || isOAuth429Execution(ctx) {
		return false
	}
	probe, _ := ctx.Value(aiOpsRecoveryProbeKey{}).(bool)
	return !probe
}

// pelicanClaudeChatMaxTokens returns an explicit output token budget for Claude
// models routed over OpenAI-compatible Chat Completions so upstreams do not fall
// back to a small default shared between thinking and HTML/SVG output. Non-Claude
// models return 0 so provider-specific defaults remain untouched.
func pelicanClaudeChatMaxTokens(modelID string, configuredMax int64) int {
	id := normalizePelicanClaudeModelID(modelID)
	if !strings.HasPrefix(id, "claude-") {
		return 0
	}
	limit := pelicanClaudeMaxTokens
	switch {
	case strings.HasPrefix(id, "claude-instant"):
		limit = pelicanClaude30MaxTokens
	case id == "claude-mythos-preview" || strings.HasPrefix(id, "claude-mythos-preview-"):
		limit = pelicanClaudeChatExtendedMaxTokens
	default:
		if major, minor, ok := parsePelicanClaudeVersion(strings.TrimPrefix(id, "claude-")); ok {
			switch {
			case major <= 2:
				limit = pelicanClaude30MaxTokens
			case major == 3:
				if (minor == 5 || minor == 7) && !strings.Contains(id, "20240620") {
					limit = pelicanClaude35MaxTokens
				} else {
					limit = pelicanClaude30MaxTokens
				}
			case major == 4:
				if minor >= 5 {
					limit = pelicanClaudeChatExtendedMaxTokens
				}
			case major >= 5:
				limit = pelicanClaudeChatExtendedMaxTokens
			}
		}
	}
	if configuredMax > 0 && configuredMax < int64(limit) {
		limit = int(configuredMax)
	}
	return limit
}

func normalizePelicanClaudeModelID(modelID string) string {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if slash := strings.LastIndexByte(id, '/'); slash >= 0 {
		id = strings.TrimSpace(id[slash+1:])
	}
	id = strings.TrimPrefix(id, "models/")
	if colon := strings.IndexByte(id, ':'); colon >= 0 {
		id = id[:colon]
	}
	for _, prefix := range []string{"us.", "eu.", "apac.", "jp.", "au.", "us-gov.", "global."} {
		id = strings.TrimPrefix(id, prefix)
	}
	id = strings.TrimPrefix(id, "anthropic.")
	id = strings.TrimSuffix(id, "-thinking")
	return id
}

func parsePelicanClaudeVersion(rest string) (int, int, bool) {
	for _, tier := range []string{"opus-", "sonnet-", "haiku-", "fable-", "mythos-"} {
		if strings.HasPrefix(rest, tier) {
			rest = strings.TrimPrefix(rest, tier)
			break
		}
	}
	major, tail, ok := readPelicanVersionPart(rest, 2)
	if !ok {
		return 0, 0, false
	}
	if len(tail) > 1 && (tail[0] == '-' || tail[0] == '.') {
		if minor, afterMinor, minorOK := readPelicanVersionPart(tail[1:], 2); minorOK &&
			(afterMinor == "" || afterMinor[0] == '-' || afterMinor[0] == '@' || afterMinor[0] == '.') {
			return major, minor, true
		}
	}
	return major, 0, true
}

func readPelicanVersionPart(s string, maxDigits int) (int, string, bool) {
	digits := 0
	val := 0
	for digits < len(s) && s[digits] >= '0' && s[digits] <= '9' {
		if digits >= maxDigits {
			return 0, "", false
		}
		val = val*10 + int(s[digits]-'0')
		digits++
	}
	if digits == 0 {
		return 0, "", false
	}
	return val, s[digits:], true
}

func createPelicanClaudePayload(modelID, prompt, reasoningEffort string) (map[string]any, error) {
	payload, err := createTestPayload(modelID)
	if err != nil {
		return nil, err
	}
	maxTokens := pelicanClaudeMaxTokens
	if chatLimit := pelicanClaudeChatMaxTokens(modelID, 0); chatLimit > 0 && chatLimit < maxTokens {
		maxTokens = chatLimit
	}
	payload["max_tokens"] = maxTokens
	if effort := pelicanClaudeEffort(modelID, reasoningEffort); effort != "" {
		payload["output_config"] = map[string]any{"effort": effort}
		if claude.SupportsAdaptiveThinking(modelID) {
			payload["thinking"] = map[string]any{"type": "adaptive"}
		}
	}
	messages, ok := payload["messages"].([]map[string]any)
	if !ok || len(messages) == 0 {
		return payload, nil
	}
	content, ok := messages[0]["content"].([]map[string]any)
	if ok && len(content) > 0 {
		content[0]["text"] = promptOrDefault(prompt)
	}
	return payload, nil
}

// pelicanClaudeEffort maps the selected reasoning level to output_config.effort
// for models that accept that level; other models keep their default behavior.
func pelicanClaudeEffort(modelID, reasoningEffort string) string {
	effort := normalizePelicanReasoningEffort(reasoningEffort)
	if effort == "" {
		return ""
	}
	for _, level := range claude.EffortLevelsForModel(modelID) {
		if level == effort {
			return effort
		}
	}
	return ""
}

// pelicanClaudeStopFailure explains an answer that ended unfinished: thinking and
// the reply share max_tokens, and a refusal can arrive before any text.
func pelicanClaudeStopFailure(stopReason, category string) string {
	switch stopReason {
	case "max_tokens":
		return pelicanErrMaxTokens
	case "refusal":
		if category != "" {
			return fmt.Sprintf("%s (category: %s)", pelicanErrRefused, category)
		}
		return pelicanErrRefused
	}
	return ""
}

func pelicanChatFinishFailure(finishReason string) string {
	switch strings.ToLower(strings.TrimSpace(finishReason)) {
	case "length", "max_tokens":
		return pelicanErrMaxTokens
	case "content_filter", "refusal":
		return pelicanErrRefused
	default:
		return ""
	}
}

func pelicanResponsesIncompleteFailure(reason string, refused bool) string {
	if refused || strings.EqualFold(strings.TrimSpace(reason), "content_filter") {
		return pelicanErrRefused
	}
	return pelicanErrMaxTokens
}

func pelicanGeminiFinishFailure(finishReason string) string {
	switch strings.ToUpper(strings.TrimSpace(finishReason)) {
	case "MAX_TOKENS":
		return pelicanErrMaxTokens
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
		return pelicanErrRefused
	default:
		return ""
	}
}

func createPelicanOpenAIPayload(modelID string, isOAuth bool, prompt, reasoningEffort string) map[string]any {
	payload := createOpenAITestPayload(modelID, isOAuth)
	input, ok := payload["input"].([]map[string]any)
	if ok && len(input) > 0 {
		content, ok := input[0]["content"].([]map[string]any)
		if ok && len(content) > 0 {
			content[0]["text"] = promptOrDefault(prompt)
		}
	}
	if effort := normalizePelicanReasoningEffort(reasoningEffort); effort != "" {
		payload["reasoning"] = map[string]any{"effort": effort}
	}
	return payload
}

func promptOrDefault(prompt string) string {
	if value := strings.TrimSpace(prompt); value != "" {
		return value
	}
	return "hi"
}
