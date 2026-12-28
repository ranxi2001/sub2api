package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requesttiming"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	openAIWSClientReadLimitBytesDefault     int64 = 64 * 1024 * 1024
	openAIWSHTTPBridgeThresholdBytesDefault int64 = 15 * 1024 * 1024
	openAIWSHTTPBridgeErrorBodyLimitBytes         = 64 * 1024
)

const openAIWSHTTPBridgeToolStateContextKey = "openai_ws_http_bridge_tool_state"

type openAIWSHTTPBridgeToolState struct {
	ClientMapping apicompat.ResponsesClientToolMapping
	ClientTools   json.RawMessage // declarations before lowering; inherited by an omitted-tools turn
	LoweredTools  json.RawMessage
}

func openAIWSHTTPBridgeToolStateFromContext(c *gin.Context) (openAIWSHTTPBridgeToolState, bool) {
	if c == nil {
		return openAIWSHTTPBridgeToolState{}, false
	}
	value, ok := c.Get(openAIWSHTTPBridgeToolStateContextKey)
	state, typed := value.(openAIWSHTTPBridgeToolState)
	return state, ok && typed
}

func setOpenAIWSHTTPBridgeToolState(c *gin.Context, state openAIWSHTTPBridgeToolState) {
	if c == nil {
		return
	}
	state.LoweredTools = append(json.RawMessage(nil), state.LoweredTools...)
	state.ClientTools = append(json.RawMessage(nil), state.ClientTools...)
	c.Set(openAIWSHTTPBridgeToolStateContextKey, state)
}

func decodeOpenAIWSHTTPBridgeLoweredTools(raw json.RawMessage) []any {
	if len(raw) == 0 {
		return nil
	}
	var tools []any
	if err := json.Unmarshal(raw, &tools); err != nil {
		return nil
	}
	return tools
}

// Both callers supply an already-normalized object (json.Marshal in
// prepareOpenAIWSHTTPBridgeBody / tool adaptation). It has unique keys. Only
// copy tools; unmarshalling every raw field would copy the full conversation.
func openAIWSHTTPBridgeRawField(body []byte, name string) (json.RawMessage, bool) {
	value := gjson.Get(openAIWSPayloadStringView(body), name)
	if !value.Exists() {
		return nil, false
	}
	return json.RawMessage(value.Raw), true
}

// The bridge encodes the request as an object with unique keys before looking
// up tools. The returned field borrows body until the tool-state setter copies it.
func openAIWSHTTPBridgeNormalizedTools(body []byte) json.RawMessage {
	tools := gjson.Get(openAIWSPayloadStringView(body), "tools")
	if !tools.Exists() {
		return nil
	}
	return openAIWSRawMessageFromResult(body, tools)
}

func openAIWSHTTPBridgeToolUpstreamName(account *Account) string {
	if account != nil && account.Platform == PlatformGrok {
		return "Grok WS HTTP bridge"
	}
	return "OpenAI WS HTTP bridge"
}

// ResolveOpenAIWSClientFirstMessageTimeout returns the effective client ingress deadline.
func ResolveOpenAIWSClientFirstMessageTimeout(cfg *config.Config) time.Duration {
	seconds := config.DefaultOpenAIWSClientFirstMessageTimeoutSeconds
	if cfg != nil && cfg.Gateway.OpenAIWS.ClientFirstMessageTimeoutSeconds > 0 {
		seconds = cfg.Gateway.OpenAIWS.ClientFirstMessageTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

func ResolveOpenAIWSClientReadLimitBytes(cfg *config.Config) int64 {
	if cfg == nil || cfg.Gateway.OpenAIWS.ClientReadLimitBytes <= 0 {
		return openAIWSClientReadLimitBytesDefault
	}
	return cfg.Gateway.OpenAIWS.ClientReadLimitBytes
}

func (s *OpenAIGatewayService) openAIWSHTTPBridgeEnabled() bool {
	return s != nil && s.cfg != nil && s.cfg.Gateway.OpenAIWS.HTTPBridgeEnabled
}

func (s *OpenAIGatewayService) shouldBridgeOpenAIWSHTTP(account *Account, payloadBytes int, previousResponseID string) bool {
	if account != nil && account.Platform == PlatformGrok {
		return true
	}
	if !s.openAIWSHTTPBridgeEnabled() {
		return false
	}
	if strings.TrimSpace(previousResponseID) != "" {
		return false
	}
	threshold, _ := s.openAIWSHTTPBridgeThreshold(account)
	return threshold > 0 && int64(payloadBytes) >= threshold
}

func (s *OpenAIGatewayService) shouldBridgeOpenAIWSPassthroughFirstMessage(account *Account, payload []byte) bool {
	if account != nil && account.Platform == PlatformGrok {
		return true
	}
	if !s.openAIWSHTTPBridgeEnabled() {
		return false
	}
	if threshold, _ := s.openAIWSHTTPBridgeThreshold(account); int64(len(payload)) < threshold {
		return false
	}
	if !json.Valid(payload) {
		return false
	}

	i := skipOpenAIWSJSONSpace(payload, 0)
	if i >= len(payload) || payload[i] != '{' {
		return false
	}
	i++
	eventType := "response.create"
	previousResponseID := ""
	typeSeen, previousResponseIDSeen := false, false
	for {
		i = skipOpenAIWSJSONSpace(payload, i)
		if payload[i] == '}' {
			break
		}
		keyStart := i
		keyEnd := scanOpenAIWSJSONString(payload, keyStart)
		i = skipOpenAIWSJSONSpace(payload, keyEnd)
		i++ // json.Valid guarantees the colon.
		i = skipOpenAIWSJSONSpace(payload, i)
		valueStart := i
		i = skipOpenAIWSJSONValue(payload, i)

		key := ""
		// A critical key is at most 20 decoded bytes. The generous encoded bound
		// covers escaped spellings without allocating attacker-sized key strings.
		if keyEnd-keyStart <= 128 {
			_ = json.Unmarshal(payload[keyStart:keyEnd], &key)
		}
		switch key {
		case "type":
			if typeSeen {
				return false
			}
			typeSeen = true
			var value *string
			if err := json.Unmarshal(payload[valueStart:i], &value); err != nil {
				return false
			}
			if value == nil || strings.TrimSpace(*value) == "" {
				eventType = "response.create"
			} else {
				eventType = strings.TrimSpace(*value)
			}
		case "previous_response_id":
			if previousResponseIDSeen {
				return false
			}
			previousResponseIDSeen = true
			var value *string
			if err := json.Unmarshal(payload[valueStart:i], &value); err != nil {
				return false
			}
			if value != nil {
				previousResponseID = strings.TrimSpace(*value)
			}
		}
		i = skipOpenAIWSJSONSpace(payload, i)
		if payload[i] == ',' {
			i++
		}
	}
	return eventType == "response.create" && previousResponseID == ""
}

func skipOpenAIWSJSONSpace(payload []byte, i int) int {
	for i < len(payload) {
		switch payload[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func scanOpenAIWSJSONString(payload []byte, i int) int {
	for i++; i < len(payload); i++ {
		switch payload[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(payload)
}

func skipOpenAIWSJSONValue(payload []byte, i int) int {
	if payload[i] == '"' {
		return scanOpenAIWSJSONString(payload, i)
	}
	if payload[i] != '{' && payload[i] != '[' {
		for i < len(payload) && payload[i] != ',' && payload[i] != '}' {
			i++
		}
		return i
	}
	depth := 0
	for ; i < len(payload); i++ {
		switch payload[i] {
		case '"':
			i = scanOpenAIWSJSONString(payload, i) - 1
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(payload)
}

func prepareOpenAIWSHTTPBridgeBody(account *Account, payload []byte) ([]byte, error) {
	return prepareOpenAIWSHTTPBridgeSessionBody(account, payload, false)
}

// Plaintext stored responses also retain their native delta representation,
// but only for a response currently bound to this API-key account. begin still
// rechecks the pointer at the actual write; this lookup cannot authorize a send.
func (r *openAIWSAgentRecovery) plaintextStoredContinuation(account *Account, source []byte) bool {
	if r == nil || r.service == nil || account == nil || account.ID <= 0 || !account.IsOpenAIApiKey() ||
		gjson.GetBytes(source, "store").Type != gjson.True || len(openAIAgentRecoveryItemDigests(source)) != 0 {
		return false
	}
	previous := gjson.GetBytes(source, "previous_response_id").String()
	if previous == "" || r.service.settingService == nil || !r.service.settingService.IsOpenAI409OmitEncryptedHistoryEnabled(r.ctx) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	scope := openAIAgentRecoveryFromContext(r.ctx)
	if scope == nil {
		return false
	}
	lookupCtx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
	defer cancel()
	owner, err := r.service.getOpenAIWSStateStore().GetResponseAccount(lookupCtx, scope.groupID, previous)
	return err == nil && owner == account.ID
}

func prepareOpenAIWSHTTPBridgeSessionBody(account *Account, payload []byte, preservePrevious bool) ([]byte, error) {
	var body map[string]any
	if err := decodeOpenAIJSONUseNumber(payload, &body); err != nil {
		return nil, err
	}
	if body == nil {
		return nil, errors.New("response.create payload must be a JSON object")
	}
	delete(body, "type")
	delete(body, "generate")
	if !preservePrevious {
		delete(body, "previous_response_id")
	}
	deleteOpenAIResponsesNoneReasoningEffortFromObject(account, body)
	body["stream"] = true
	return json.Marshal(body)
}

type openAIWSToolCallReplayCollector struct {
	items      []json.RawMessage
	seen       map[string]struct{}
	all        openAIWSReplayOutput
	reserve    func(int) bool
	disabled   bool
	overflow   bool
	finalItems []json.RawMessage
	hasVideo   bool
}

func (c *openAIWSToolCallReplayCollector) videoReplayItem(item gjson.Result) gjson.Result {
	// Video replay requires the entire output in order, including encrypted
	// reasoning. A client read can omit execution in the response, but the
	// replayed input must specify it. Only patch our copy of the item.
	if isCodexVideoCallItemType(item.Get("type").String()) {
		c.hasVideo = true
		return normalizeVideoReplayItem(item)
	}
	return item
}

func normalizeVideoReplayItem(item gjson.Result) gjson.Result {
	if item.Get("type").String() == "video_read_call" && item.Get("execution").Type == gjson.Null &&
		item.Get("video_id").String() != "" && item.Get("file_id").String() == "" {
		if raw, err := sjson.Set(item.Raw, "execution", "client"); err == nil {
			return gjson.Parse(raw)
		}
	}
	return item
}

func (c *openAIWSToolCallReplayCollector) AddEvent(eventType string, message []byte) {
	if c.disabled || c.overflow {
		return
	}
	if (eventType == "response.completed" || eventType == "response.done") && openAIAgentCompletedResponse(message, true) {
		output := gjson.Get(openAIWSPayloadStringView(message), "response.output")
		if output.IsArray() && len(output.Array()) > 0 {
			c.finalItems = nil
			output.ForEach(func(_, item gjson.Result) bool {
				item = c.videoReplayItem(item)
				if c.reserve != nil && !c.reserve(len(item.Raw)+responsesWSBridgeHistoryItemOverhead) {
					c.overflow = true
					return false
				}
				c.finalItems = append(c.finalItems, json.RawMessage(item.Raw))
				return true
			})
			if c.overflow {
				c.finalItems, c.items, c.seen = nil, nil, nil
				c.all = openAIWSReplayOutput{}
				return
			}
		}
	}
	forEachOpenAIWSReplayOutputItem(eventType, message, func(item gjson.Result) bool {
		item = c.videoReplayItem(item)
		c.all.addItem(item)
		if !c.hasVideo && !c.all.overflow {
			c.addItem(item)
		}
		c.overflow = c.overflow || c.all.overflow
		if c.overflow {
			c.all = openAIWSReplayOutput{}
			c.items, c.seen, c.finalItems = nil, nil, nil
		}
		return !c.overflow
	})
}

func forEachOpenAIWSReplayOutputItem(eventType string, message []byte, add func(gjson.Result) bool) {
	body := openAIWSPayloadStringView(message)
	switch strings.TrimSpace(eventType) {
	case "response.output_item.done":
		add(gjson.Get(body, "item"))
	case "response.completed", "response.done":
		output := gjson.Get(body, "response.output")
		if output.IsArray() {
			output.ForEach(func(_, item gjson.Result) bool {
				return add(item)
			})
		}
	}
}

// Items and AllItems return independent slice headers with immutable item bytes.
func (c *openAIWSToolCallReplayCollector) Items() []json.RawMessage {
	if c.hasVideo {
		return c.AllItems()
	}
	return slices.Clone(c.items)
}

func (c *openAIWSToolCallReplayCollector) AllItems() []json.RawMessage {
	return slices.Clone(c.all.items)
}

// openAIWSReplayOutput collects completed output items once, even when both
// output_item.done and the terminal response carry the same item.
type openAIWSReplayOutput struct {
	items    []json.RawMessage
	seen     map[string]struct{}
	overflow bool
	reserve  func(int) bool
}

func (c *openAIWSReplayOutput) addItem(item gjson.Result) {
	if c.overflow || !item.Exists() || item.Type != gjson.JSON {
		return
	}
	raw := strings.TrimSpace(item.Raw)
	if raw == "" || !strings.HasPrefix(raw, "{") || strings.TrimSpace(item.Get("type").String()) == "" {
		return
	}
	key := strings.TrimSpace(item.Get("id").String())
	if key == "" {
		key = strings.TrimSpace(item.Get("call_id").String())
	}
	if key == "" {
		key = raw
	}
	if _, ok := c.seen[key]; ok {
		return
	}
	if c.reserve != nil && !c.reserve(len(raw)+responsesWSBridgeHistoryItemOverhead+len(key)) {
		c.overflow = true
		c.items = nil
		c.seen = nil
		return
	}
	if c.seen == nil {
		c.seen = make(map[string]struct{})
	}
	// Event buffers can be reused by streaming writers. Own the item and key.
	c.seen[strings.Clone(key)] = struct{}{}
	c.items = append(c.items, json.RawMessage(raw))
}

func (c *openAIWSToolCallReplayCollector) addItem(item gjson.Result) {
	if !item.Exists() || item.Type != gjson.JSON {
		return
	}
	raw := strings.TrimSpace(item.Raw)
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return
	}
	if !isCodexToolCallContextItemType(item.Get("type").String()) {
		return
	}
	key := strings.TrimSpace(item.Get("id").String())
	if key == "" {
		key = strings.TrimSpace(item.Get("call_id").String())
	}
	if key == "" {
		key = raw
	}
	if _, ok := c.seen[key]; ok {
		return
	}
	if c.reserve != nil && !c.reserve(len(raw)+responsesWSBridgeHistoryItemOverhead+len(key)) {
		c.overflow = true
		return
	}
	if c.seen == nil {
		c.seen = make(map[string]struct{})
	}
	c.seen[strings.Clone(key)] = struct{}{}
	c.items = append(c.items, json.RawMessage(raw))
}

func buildOpenAIWSHTTPBridgeErrorEvent(statusCode int, message string, source ...[]byte) []byte {
	message = strings.TrimSpace(message)
	if message == "" {
		message = http.StatusText(statusCode)
	}
	if message == "" {
		message = "upstream request failed"
	}
	errorBody := map[string]any{"type": "upstream_error", "message": message}
	if len(source) > 0 {
		if code, safeMessage, ok := OpenAIUpstreamRecoveryRateLimit(statusCode, source[0]); ok {
			errorBody = map[string]any{"type": "rate_limit_error", "code": code, "message": safeMessage}
		} else {
			// Preserve only the standard error identity fields, not an arbitrary
			// upstream envelope. The caller already sanitized the message.
			for _, field := range []string{"code", "type", "param"} {
				value := gjson.GetBytes(source[0], "error."+field)
				if value.Type == gjson.String && value.String() != "" {
					errorBody[field] = value.String()
				}
			}
		}
	}
	event := map[string]any{
		"type":            "error",
		"sequence_number": 0,
		"status":          statusCode,
		"error":           errorBody,
	}
	body, err := json.Marshal(event)
	if err != nil {
		return []byte(`{"type":"error","sequence_number":0,"error":{"type":"upstream_error","message":"upstream request failed"}}`)
	}
	return body
}

// buildOpenAIWSHTTPBridgeFailedEvent synthesizes response.failed for a turn that
// ended on a bare error. created_at and sequence_number are always written:
// strict clients (grok-build, Codex) reject the frame without them.
func buildOpenAIWSHTTPBridgeFailedEvent(responseID, model string, createdAt int64, source []byte, fallbackMessage string) []byte {
	errorType := strings.TrimSpace(gjson.GetBytes(source, "error.type").String())
	if errorType == "" {
		errorType = strings.TrimSpace(gjson.GetBytes(source, "response.error.type").String())
	}
	code := strings.TrimSpace(gjson.GetBytes(source, "error.code").String())
	if code == "" {
		code = strings.TrimSpace(gjson.GetBytes(source, "response.error.code").String())
	}
	if code == "" {
		code = "upstream_error"
	}
	message := extractOpenAISSEErrorMessage(source)
	if message == "" {
		message = strings.TrimSpace(fallbackMessage)
	}
	if message == "" {
		message = "Upstream response failed"
	}
	errorBody := map[string]any{"code": code, "message": message}
	if errorType != "" {
		errorBody["type"] = errorType
	}
	if createdAt <= 0 {
		createdAt = time.Now().Unix()
	}
	sequenceNumber := openAIResponsesFailedSequenceNumber(source)
	response := map[string]any{
		"id": responseID, "object": "response", "created_at": createdAt, "status": "failed",
		"output": []any{}, "error": errorBody,
	}
	if model = strings.TrimSpace(model); model != "" {
		response["model"] = model
	}
	body, err := json.Marshal(map[string]any{"type": "response.failed", "sequence_number": sequenceNumber, "response": response})
	if err != nil {
		return []byte(`{"type":"response.failed","sequence_number":` + strconv.FormatInt(sequenceNumber, 10) +
			`,"response":{"object":"response","created_at":` + strconv.FormatInt(createdAt, 10) +
			`,"status":"failed","output":[],"error":{"code":"upstream_error","message":"Upstream response failed"}}}`)
	}
	return body
}

func (s *OpenAIGatewayService) proxyOpenAIWSHTTPBridgeTurn(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	token string,
	payload []byte,
	payloadBytes int,
	originalModel string,
	imageBillingModel string,
	imageSizeTier string,
	imageInputSize string,
	grokCacheIdentity string,
	turn int,
	writeClientMessage func([]byte) error,
) (*OpenAIForwardResult, error) {
	if s == nil {
		return nil, errors.New("service is nil")
	}
	if s.httpUpstream == nil {
		return nil, errors.New("openai http upstream is nil")
	}
	if account == nil {
		return nil, errors.New("account is nil")
	}
	if writeClientMessage == nil {
		return nil, errors.New("client websocket writer is nil")
	}
	ctx = withOpenAITransportMode(ctx, "http_bridge")
	responseModelObserver := &upstreamResponseModelObserver{search: newNativeSearchObservation(account)}
	defer responseModelObserver.search.emit(ctx)

	strictSession := smartProtocolStrict(ctx)
	statefulSession := smartProtocolStateful(ctx)
	preserveAgentHistory := s.preserveOpenAIAgentHistory(payload)
	if statefulSession && gjson.GetBytes(payload, "store").Type != gjson.True {
		return nil, denyOpenAITurn("http_session_requires_storage")
	}

	// Native opaque tasks keep their response anchor. The recovery send gate
	// below verifies its account binding and intact input before any HTTP write.
	// Do not enable storage or change another adapter's continuation policy.
	preserveAgentPrevious := openAIWSAgentRecoveryFromContext(ctx) != nil && account.IsOpenAI() && len(openAIAgentRecoveryItemDigests(payload)) > 0
	preserveStoredPrevious := openAIWSAgentRecoveryFromContext(ctx).plaintextStoredContinuation(account, payload)
	body, err := prepareOpenAIWSHTTPBridgeSessionBody(account, payload, statefulSession || preserveAgentPrevious || preserveStoredPrevious)
	if err != nil {
		return nil, fmt.Errorf("prepare http bridge body: %w", err)
	}
	// Codex fingerprint convergence, same as Forward / forwardOpenAIPassthrough. Builders only read
	// staged IDs; without staging, the bridge sends no account-level session_id, so clients without
	// prompt_cache_key get random upstream prompt-cache routing and rarely hit the cache.
	stageCodexFingerprintIDs(c, nil)
	if account.UsesOpenAICodexProtocol() && !s.harvestPinsCodexIdentity(ctx, account, extractOpenAICodexTicketModel(body)) {
		var clientHeaders http.Header
		if c != nil && c.Request != nil {
			clientHeaders = c.Request.Header
		}
		fpIDs := resolveCodexFingerprintIDsFromRequest(account, clientHeaders)
		if fpIDs != nil {
			fpBody, fpChanged, fpErr := applyCodexFingerprintClientMetadataRaw(body, fpIDs)
			if fpErr != nil {
				return nil, fmt.Errorf("apply http bridge codex fingerprint: %w", fpErr)
			}
			if fpChanged {
				body = fpBody
			}
		}
		stageCodexFingerprintIDs(c, fpIDs)
	}
	var grokIntentSourceBody []byte
	var clientToolMapping apicompat.ResponsesClientToolMapping
	functionToolUpstream := (account.Platform == PlatformOpenAI && account.Type == AccountTypeAPIKey) || account.Platform == PlatformGrok
	if functionToolUpstream {
		var grokExplicitToolsField, grokExplicitToolIntent bool
		if account.Platform == PlatformGrok {
			grokIntentSourceBody = append([]byte(nil), body...)
			grokExplicitToolsField = openAIWSHTTPBridgeNormalizedTools(grokIntentSourceBody) != nil
			grokExplicitToolIntent = hasGrokResponsesToolIntent(grokIntentSourceBody)
			body, err = sanitizeGrokResponsesInput(body)
			if err != nil {
				return nil, fmt.Errorf("sanitize Grok WS HTTP bridge input: %w", err)
			}
		}
		inheritedState, _ := openAIWSHTTPBridgeToolStateFromContext(c)
		clientTools := inheritedState.ClientTools
		if currentTools := openAIWSHTTPBridgeNormalizedTools(body); currentTools != nil {
			clientTools = currentTools
		}
		inheritedLoweredTools := decodeOpenAIWSHTTPBridgeLoweredTools(inheritedState.LoweredTools)
		body, clientToolMapping, err = adaptResponsesClientToolsForFunctionUpstreamWithMapping(
			body,
			openAIWSHTTPBridgeToolUpstreamName(account),
			inheritedState.ClientMapping,
			inheritedLoweredTools,
		)
		if err != nil {
			return nil, fmt.Errorf("adapt %s client tools: %w", openAIWSHTTPBridgeToolUpstreamName(account), err)
		}
		if account.Platform == PlatformGrok && !grokExplicitToolsField && !grokExplicitToolIntent && len(inheritedLoweredTools) > 0 && hasGrokResponsesToolIntent(body) {
			// This continuation omitted tools, so the pre-adapter source cannot
			// represent the effective inherited declarations. Cache routing must
			// see the rehydrated tool intent or it will replace client functions
			// with the native-search tool-free route. Explicit current-turn tool
			// intent still uses the original pre-sanitization source above.
			grokIntentSourceBody = append(grokIntentSourceBody[:0], body...)
		}
		loweredTools := inheritedState.LoweredTools
		if currentTools := openAIWSHTTPBridgeNormalizedTools(body); currentTools != nil {
			loweredTools = currentTools
		}
		setOpenAIWSHTTPBridgeToolState(c, openAIWSHTTPBridgeToolState{
			ClientMapping: clientToolMapping,
			ClientTools:   clientTools,
			LoweredTools:  loweredTools,
		})
	}
	responsesLite := account.Platform != PlatformGrok && isOpenAIResponsesLiteWebSocketPayload(payload)
	if responsesLite {
		liteBody, liteChanged, liteErr := normalizeOpenAIResponsesLitePayloadForAccount(body, account)
		if liteErr != nil {
			return nil, fmt.Errorf("normalize responses Lite payload: %w", liteErr)
		}
		if liteChanged {
			body = liteBody
		}
	}
	if body, err = compactOpenAIWSHTTPBridgeAdditionalToolsIDs(account, body); err != nil {
		return nil, fmt.Errorf("normalize http bridge additional_tools ids: %w", err)
	}

	// store=false cannot carry a provider-side response pointer over HTTP.
	// The ingress has reconstructed this same bridge's history; retain an immutable
	// proof before request construction, rather than trusting final wire bytes.
	if !s.openAILegacyCompatibility() && openAIWSPlaintextBridgeAccount(account) && s.settingService != nil && s.settingService.IsOpenAI409OmitEncryptedHistoryEnabled(ctx) {
		source, _ := ctx.Value(openAIWSAgentSourceKey{}).([]byte)
		previous := gjson.GetBytes(source, "previous_response_id").String()
		// The ingress has already stripped invalid item IDs. Derive that one
		// permitted normalization from the original frame, never from final wire.
		normalizedSource, _, normalizationErr := sanitizeOpenAIResponsesInputItemIDs(source)
		originalInput, historyInput := gjson.GetBytes(source, "input"), gjson.GetBytes(payload, "input")
		if previous != "" && gjson.GetBytes(payload, "previous_response_id").String() == previous &&
			gjson.GetBytes(source, "store").Type == gjson.False && !gjson.GetBytes(body, "previous_response_id").Exists() &&
			len(openAIAgentRecoveryItemDigests(source)) == 0 && len(openAIAgentRecoveryItemDigests(payload)) == 0 &&
			originalInput.IsArray() && historyInput.IsArray() && len(historyInput.Array()) >= len(originalInput.Array()) {
			current := originalInput.Array()
			history := historyInput.Array()
			var tail []json.RawMessage
			for _, item := range history[len(history)-len(current):] {
				tail = append(tail, json.RawMessage(item.Raw))
			}
			if len(current) > 0 {
				encoded, encodeErr := json.Marshal(tail)
				if encodeErr == nil && normalizationErr == nil && openAIAgentRecoveryInputDigest(normalizedSource) == openAIAgentRecoveryInputDigest(append(append([]byte(`{"input":`), encoded...), '}')) {
					recovery := openAIWSAgentRecoveryFromContext(ctx)
					if recovery == nil {
						return nil, openAIAgentRecoveryError("wire_changed")
					}
					recovery.mu.Lock()
					anchor := recovery.completedBridge
					initial := openAIAgentRecoveryFromContext(recovery.ctx)
					model := initial.model
					if forward, ok := openAIForwardModelFromContext(c.Request.Context()); ok && forward.model != "" {
						model = forward.model
					}
					scope := openAIAgentRecoveryFromContext(s.WithOpenAIAgentMessageRecovery(ctx, c, source, recovery.session, model))
					valid := anchor.response != "" && anchor == openAIWSBridgeAnchor(scope, account, previous)
					recovery.mu.Unlock()
					if !valid {
						return nil, openAIAgentRecoveryError("wire_changed")
					}
					ctx = context.WithValue(ctx, openAIWSPlaintextProjectionKey{}, &openAIWSPlaintextProjection{
						anchor:    anchor,
						accountID: account.ID, previous: previous, sourceInput: openAIAgentRecoveryInputDigest(source), sourceControls: openAI409ControlsDigest(source),
						input: openAIAgentRecoveryInputDigest(body), controls: openAI409ControlsDigest(body), history: append([]byte(nil), payload...),
					})
				}
			}
		}
	}

	upstreamCtx, startDrain, releaseUpstreamCtx := openAIWSDrainContext(ctx)
	defer releaseUpstreamCtx()
	buildUpstreamRequest := func(requestBody []byte) (*http.Request, error) {
		var upstreamReq *http.Request
		var buildErr error
		if account.Platform == PlatformGrok {
			upstreamReq, buildErr = buildGrokResponsesRequest(upstreamCtx, c, account, requestBody, token, grokCacheIdentity, s.cfg, s.settingService)
		} else {
			upstreamReq, buildErr = s.buildUpstreamRequestOpenAIPassthrough(upstreamCtx, c, account, requestBody, token)
		}
		if buildErr != nil {
			return nil, buildErr
		}
		if responsesLite {
			upstreamReq.Header.Set(responsesLiteHeader, "true")
		}
		if err := applyMappedGPT55LiteCompatibility(upstreamReq, account, requestBody); err != nil {
			return nil, err
		}
		return upstreamReq, nil
	}
	if account.Platform == PlatformGrok {
		upstreamModel := resolveGrokWSUpstreamModel(account, body, originalModel)
		body, err = patchGrokResponsesBody(body, upstreamModel)
		if err != nil {
			return nil, err
		}
		grokMixedCacheIntentBody := append([]byte(nil), body...)
		body, err = applyGrokResponsesCacheIdentity(body, grokIntentSourceBody, grokCacheIdentity, account.IsGrokOAuth())
		if err != nil {
			return nil, fmt.Errorf("apply grok prompt cache identity: %w", err)
		}
		body, err = applyGrokFreeRequestToolCacheRoute(c, body, grokMixedCacheIntentBody, account, grokCacheIdentity)
		if err != nil {
			return nil, fmt.Errorf("apply grok Free function-tool cache route: %w", err)
		}
	}
	actualModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	if actualModel == "" {
		actualModel = canonicalOpenAIAccountSchedulingModel(account, originalModel)
	}
	SetOpsUpstreamModel(c, actualModel)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	if c != nil {
		c.Set("openai_passthrough", true)
		c.Set("openai_ws_http_bridge", true)
	}

	turnStart := requesttiming.Now(ctx)
	var forwardStart time.Time
	rejectedFieldRetryState := newOpenAIResponsesRejectedFieldRetryState(body)
	var resp *http.Response
	for {
		upstreamReq, buildErr := buildUpstreamRequest(body)
		if buildErr != nil {
			return nil, buildErr
		}
		latest, admissionErr := s.admitOpenAITurn(ctx, c, account, actualModel, body)
		if admissionErr == nil && statefulSession && (latest.ID != account.ID || latest.AuthConnectionID != account.AuthConnectionID || latest.AuthConnectionRevision != account.AuthConnectionRevision || !smartProtocolHTTPSupported(latest)) {
			admissionErr = denyOpenAITurn("authorization_binding_changed")
		}
		if admissionErr == nil {
			admissionErr = s.applyOpenAICodexTicket(ctx, latest, actualModel, upstreamReq.Header)
		}
		if admissionErr != nil {
			// The bridge can reach this point on continuation turns after the
			// ingress loop has already persisted response/session affinity. Do
			// not leave that state pointing at an account which just failed the
			// authoritative pre-send check.
			s.invalidateOpenAIWSTurnStateAfterAdmissionFailureForRequest(
				ctx,
				c,
				payload,
				account.ID,
				admissionErr,
			)
			if forwardStart.IsZero() {
				source, _ := ctx.Value(openAIWSAgentSourceKey{}).([]byte)
				admissionErr = openAIWSUnsentTurn(admissionErr, source, originalModel, turn)
			}
			return nil, admissionErr
		}
		if recovery := openAIWSAgentRecoveryFromContext(ctx); recovery != nil {
			source, _ := ctx.Value(openAIWSAgentSourceKey{}).([]byte)
			if err := recovery.begin(latest, source, body, upstreamReq, "http_bridge"); err != nil {
				if forwardStart.IsZero() {
					return nil, openAIWSUnsentAgentTurn(err, source, originalModel, turn)
				}
				return nil, openAIWSAgentRecoveryClose(err)
			}
		}
		// Only crossing the physical send boundary makes this turn ineligible
		// for unsent recovery, including any later rejected-field attempt.
		if forwardStart.IsZero() {
			forwardStart = requesttiming.Now(ctx)
		}
		resp, err = s.doOpenAIUpstream(upstreamReq, proxyURL, account)
		if err != nil {
			var phaseTimeout *openAIHTTPPhaseTimeout
			if errors.As(err, &phaseTimeout) {
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{Platform: account.Platform, AccountID: account.ID,
					UpstreamStatusCode: http.StatusGatewayTimeout, Kind: phaseTimeout.phase, Message: phaseTimeout.Error()})
				setOpsUpstreamError(c, http.StatusGatewayTimeout, phaseTimeout.Error(), "")
				clientError := buildOpenAIWSHTTPBridgeErrorEvent(http.StatusGatewayTimeout, phaseTimeout.Error())
				if writeErr := writeClientMessage(clientError); writeErr == nil {
					markOpenAIWSClientVisibleFailure(c, "error", clientError)
				}
				return nil, err
			}
			if IsOpenAIRPMError(err) {
				return nil, err
			}
			if upstreamCtx.Err() != nil {
				return nil, context.Cause(upstreamCtx)
			}
			if resetErr, handled := handleOpenAIHTTP2PeerReset(c, account, "", err, writeClientMessage); handled {
				return nil, resetErr
			}
			if turn == 1 && !strictSession {
				return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, err, true)
			}
			safeErr := sanitizeUpstreamErrorMessage(err.Error())
			clientError := buildOpenAIWSHTTPBridgeErrorEvent(http.StatusBadGateway, "Upstream request failed")
			if writeErr := writeClientMessage(clientError); writeErr == nil {
				markOpenAIWSClientVisibleFailure(c, "error", clientError)
			}
			return nil, fmt.Errorf("upstream http bridge request failed: %s", safeErr)
		}
		if resp.StatusCode < 400 {
			break
		}

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, openAIWSHTTPBridgeErrorBodyLimitBytes))
		_ = resp.Body.Close()
		cyberHit := markOpenAICyberPolicyEvent(c, respBody, resp.StatusCode, nil)
		openAISafetyHit := !cyberHit && MarkOpenAIUpstreamSafetyEvent(c, resp.StatusCode, respBody, resp.Header.Get("x-request-id"))
		if readErr == nil && len(respBody) < openAIWSHTTPBridgeErrorBodyLimitBytes {
			if failure := s.observeMediaRejection(ctx, c, account, body, resp.StatusCode, resp.Header, respBody, turn == 1 && !strictSession && !preserveAgentHistory); failure != nil && failure.ShouldRetryNextAccount() {
				return nil, failure
			}
		}
		if resp.StatusCode == http.StatusBadRequest &&
			extractUpstreamErrorCode(respBody) == openAIWSFallbackReasonInvalidEncryptedContent {
			s.markOpenAIWSInvalidEncryptedContentLineageFromPayload(
				c, body, "ingress_ws_http_bridge_invalid_encrypted_lineage_mark", account.ID, turn, respBody,
			)
		}
		retryBody, retryReason, changed, retryErr := normalizeOpenAIResponsesRejectedFieldRetryBody(resp.StatusCode, body, respBody)
		if retryErr != nil {
			return nil, fmt.Errorf("normalize websocket http bridge rejected field retry: %w", retryErr)
		}
		if !strictSession && OpenAIWSAgentRecoveryCanRetry(ctx) && changed && rejectedFieldRetryState.Allow(retryBody) {
			logOpenAIWSModeInfo(
				"ingress_ws_http_bridge_rejected_field_retry account_id=%d turn=%d reason=%s",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(retryReason, openAIWSLogValueMaxLen),
			)
			body = retryBody
			payloadBytes = len(body)
			continue
		}

		upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
		if upstreamMsg == "" {
			upstreamMsg = http.StatusText(resp.StatusCode)
		}
		shouldFailover := s.shouldFailoverOpenAIUpstreamResponse(account, resp.StatusCode, upstreamMsg, respBody)
		if account.Platform == PlatformGrok {
			shouldFailover = s.shouldFailoverGrokUpstreamError(resp.StatusCode, respBody)
			s.handleGrokAccountUpstreamError(withGrokTeamRateLimitModel(ctx, resolveGrokWSUpstreamModel(account, body, originalModel)), account, resp.StatusCode, resp.Header, respBody)
			if shouldFailover && (turn == 1 || resp.StatusCode == http.StatusTooManyRequests) {
				return nil, newOpenAIUpstreamFailoverError(resp.StatusCode, resp.Header, respBody, upstreamMsg, false).WithGrokForbiddenPolicy(account)
			}
		} else if !strictSession && !preserveAgentHistory && ctx.Err() == nil && shouldFailover &&
			(turn == 1 || resp.StatusCode == http.StatusTooManyRequests ||
				isOpenAIExplicitAccountCredential401(resp.StatusCode, resp.Header, respBody)) {
			return nil, s.handleFailoverErrorResponsePassthrough(ctx, resp, c, account, body, respBody)
		}
		if account.Platform != PlatformGrok && !cyberHit && !openAISafetyHit && (shouldFailover || shouldCooldownOpenAITransientUpstreamError(resp.StatusCode, respBody)) {
			s.handleOpenAIAccountUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, actualModel)
		}
		clientError := buildOpenAIWSHTTPBridgeErrorEvent(resp.StatusCode, upstreamMsg)
		_, _, safeOwnerLimit := OpenAIUpstreamRecoveryRateLimit(resp.StatusCode, respBody)
		if preserveAgentHistory || safeOwnerLimit || gjson.GetBytes(respBody, "error.code").String() == "model_not_found" || gjson.GetBytes(respBody, "error.code").String() == "insufficient_quota" {
			clientError = buildOpenAIWSHTTPBridgeErrorEvent(resp.StatusCode, upstreamMsg, respBody)
		}
		if writeErr := writeClientMessage(clientError); writeErr == nil {
			markOpenAIWSClientVisibleFailure(c, "error", clientError)
		}
		if scopedErr := grokRequestScopedResponseError(account, resp.StatusCode, respBody, upstreamMsg); scopedErr != nil {
			return nil, scopedErr
		}
		return nil, fmt.Errorf("upstream http bridge error: status=%d message=%s", resp.StatusCode, upstreamMsg)
	}
	ctx = bindOpenAI429ResponseObservation(ctx, resp, c)
	defer func() { _ = resp.Body.Close() }()
	// upstreamCtx cancellation interrupts the transport read. Keep Body.Close
	// on this reader's goroutine: compressed bodies cannot close during Read.
	if account.Platform == PlatformGrok {
		s.updateGrokUsageFromResponse(withGrokTeamRateLimitModel(ctx, resolveGrokWSUpstreamModel(account, body, originalModel)), account, resp.Header, resp.StatusCode)
	}

	responseID := ""
	usage := OpenAIUsage{}
	usageObserved := false
	imageCounter := newOpenAIImageOutputCounter()
	var firstTokenMs *int
	var firstEventMs *int
	var firstActualContentMs *int
	firstActualContentKind := ""
	reqStream := openAIWSPayloadBoolFromRaw(body, "stream", true)
	eventCount := 0
	tokenEventCount := 0
	terminalEventCount := 0
	replayCollector := &openAIWSToolCallReplayCollector{}
	if budget, _ := ctx.Value(openAIWSBridgeReplayCollectorKey{}).(*openAIWSBridgeReplayBudget); budget != nil {
		replayCollector.all.reserve = budget.reserve
		replayCollector.reserve = budget.reserve
		replayCollector.disabled = budget.disabled
		defer func() { budget.overflow = budget.overflow || replayCollector.overflow }()
	}
	deliveredOutput := openAIWSHTTPBridgeOutputHistory{reserve: replayCollector.reserve, disabled: replayCollector.disabled}
	preserveOAuthOutput := account.IsOpenAIOAuth() && openAIWSPlaintextBridgeAccount(account)
	firstEventType := ""
	lastEventType := ""
	upstreamTerminalEvent := ""
	sawDone := false
	wroteDownstream := false
	pendingClientMessages := make([][]byte, 0, 4)
	pendingClientMessageBytes := int64(0)
	capacityFailoverSuppressedLogged := false
	clientDisconnected := false
	officialOpenAIResponses := account != nil && account.Platform == PlatformOpenAI
	bareErrorPending := false
	var bareErrorPayload []byte
	var createdAtStamper responsesCreatedAtStamper
	bareErrorMessage := ""
	failureAccountSideEffectsApplied := false
	mappedModel := actualModel
	needModelReplace := false
	var mappedModelBytes []byte
	if originalModel != "" {
		needModelReplace = mappedModel != "" && mappedModel != originalModel
		if needModelReplace {
			mappedModelBytes = []byte(mappedModel)
		}
	}

	resultWithUsage := func() *OpenAIForwardResult {
		imageCount := imageCounter.Count()
		result := &OpenAIForwardResult{
			RequestID:                     responseID,
			Usage:                         usage,
			UsageUnavailable:              strictSession && !usageObserved,
			ObservedUsageOnError:          strictSession && usageObserved,
			streamReadIncomplete:          strictSession && upstreamTerminalEvent == "",
			Model:                         originalModel,
			UpstreamModel:                 mappedModel,
			UpstreamResponseModel:         responseModelObserver.Model(),
			UpstreamResponseModelConflict: responseModelObserver.Conflict(),
			UpstreamResponseServiceTier:   responseModelObserver.ServiceTier(),
			ServiceTier:                   resolvedOpenAIUpstreamServiceTierFromObserver(responseModelObserver, sentServiceTier(ctx, extractOpenAIServiceTierFromBody(body))),
			ReasoningEffort:               ApplyThinkingEnabledFallback(extractOpenAIReasoningEffortFromBody(body, mappedModel, originalModel), body, mappedModel),
			Stream:                        reqStream,
			OpenAIWSMode:                  true,
			UpstreamTerminalEvent:         upstreamTerminalEvent,
			ResponseHeaders:               cloneHeader(resp.Header),
			Duration:                      requesttiming.Now(ctx).Sub(turnStart),
			FirstTokenMs:                  firstTokenMs,
			FirstUpstreamEventMs:          firstEventMs,
			FirstActualContentMs:          firstActualContentMs,
			FirstActualContentKind:        firstActualContentKind,
			UpstreamProtocol:              "http",
		}
		applyOpenAIQueueTiming(result, openAIWSQueueArrival(ctx), forwardStart, turnStart, "ws_frame_http_bridge", "first_forward_including_internal_retries")
		replayInput := replayCollector.Items()
		if !s.openAILegacyCompatibility() && account.IsOpenAIApiKey() && s.settingService != nil && s.settingService.IsOpenAI409OmitEncryptedHistoryEnabled(ctx) {
			// Same-response reconstruction needs assistant messages as well as
			// calls. RawMessage storage preserves numbers and tool schemas.
			replayInput = replayCollector.AllItems()
			if replayCollector.finalItems != nil {
				replayInput = slices.Clone(replayCollector.finalItems)
			}
		}
		if len(replayInput) > 0 {
			result.wsReplayInput = replayInput
			result.wsReplayInputExists = true
		}
		result.wsAccountFailoverReplayInput = replayCollector.AllItems()
		if preserveOAuthOutput {
			// Both continuation and account-failover history must exclude failed,
			// incomplete and undelivered turns, including disconnect usage drains.
			result.wsReplayInput = nil
			result.wsReplayInputExists = false
			result.wsAccountFailoverReplayInput = nil
			if deliveredOutput.completed && !clientDisconnected && ctx.Err() == nil && deliveredOutput.responseID == responseID {
				result.wsReplayInput = slices.Clone(deliveredOutput.output)
				result.wsReplayInputExists = true
				result.wsAccountFailoverReplayInput = slices.Clone(deliveredOutput.output)
			}
		}
		if imageCount > 0 {
			result.ImageCount = imageCount
			result.ImageSize = imageSizeTier
			result.ImageInputSize = imageInputSize
			result.ImageOutputSizes = imageCounter.Sizes()
			result.BillingModel = imageBillingModel
		}
		return result
	}

	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	if hasResponsesClientToolMapping(clientToolMapping) {
		resp.Body = newResponsesClientToolStreamBody(resp.Body, clientToolMapping, maxLineSize)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanBuf := getSSEScannerBuf64K()
	scanner.Buffer(scanBuf[:0], maxLineSize)
	defer putSSEScannerBuf64K(scanBuf)

	pendingSSEEventType := ""
	invalidEncryptedTracker := &openAIWSInvalidEncryptedTurnTracker{
		svc:         s,
		groupID:     getOpenAIGroupIDFromContext(c),
		sessionHash: s.openAIWSLineageSessionHashFromContext(c, body),
		apiKeyID:    getAPIKeyIDFromContext(c),
		accountID:   account.ID,
		turn:        turn,
		logKey:      "ingress_ws_http_bridge_invalid_encrypted_lineage_mark",
		payload:     body,
	}
	defer invalidEncryptedTracker.flush()
	finalizeBareError := func() error {
		if !bareErrorPending {
			return nil
		}
		if !failureAccountSideEffectsApplied {
			failureAccountSideEffectsApplied = s.handleOpenAIWSFailureAccountSideEffects(openAIWSForwardStreamPhaseContext(ctx, wroteDownstream, bareErrorPayload), account, mappedModel, resp.Header, bareErrorPayload)
		}
		upstreamTerminalEvent = "response.failed"
		if clientDisconnected {
			return nil
		}
		clientMessage := buildOpenAIWSHTTPBridgeFailedEvent(responseID, originalModel, createdAtStamper.Value(), bareErrorPayload, bareErrorMessage)
		if rewritten, changed := sanitizeOpenAICapacityShedErrorCodeForClient(clientMessage); changed {
			clientMessage = rewritten
		}
		messages := append(pendingClientMessages, clientMessage)
		pendingClientMessages = nil
		pendingClientMessageBytes = 0
		for _, message := range messages {
			if err := writeClientMessage(message); err != nil {
				if isOpenAIWSClientDisconnectError(err) {
					clientDisconnected = true
					return nil
				}
				return fmt.Errorf("write synthesized websocket response.failed: %w", err)
			}
			wroteDownstream = true
		}
		markOpenAIWSClientVisibleFailure(c, "response.failed", clientMessage)
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if eventType, ok := extractOpenAISSEEventLine(line); ok {
			pendingSSEEventType = eventType
			continue
		}
		if strings.TrimSpace(line) == "" {
			pendingSSEEventType = ""
			continue
		}
		data, ok := extractOpenAISSEDataLine(line)
		if !ok {
			continue
		}
		trimmedData := strings.TrimSpace(data)
		if trimmedData == "" {
			continue
		}
		if trimmedData == "[DONE]" {
			sawDone = true
			continue
		}

		upstreamMessage := []byte(openAICompatPayloadWithEventType(trimmedData, pendingSSEEventType))
		if normalized, changed := normalizeCompletedImageGenerationStatus(upstreamMessage); changed {
			upstreamMessage = normalized
		}
		eventType, eventResponseID, _ := parseOpenAIWSEventEnvelope(upstreamMessage)
		responseModelObserver.ObserveOpenAI(upstreamMessage, eventType)
		if responseID == "" && eventResponseID != "" {
			responseID = eventResponseID
		}
		if eventType != "" {
			eventCount++
			if firstEventType == "" {
				ms := int(time.Since(turnStart).Milliseconds())
				firstEventMs = &ms
				requesttiming.Mark(ctx, "ws_first_upstream_event")
				firstEventType = eventType
			}
			lastEventType = eventType
		}
		if firstActualContentMs == nil {
			if kind := openai.ResponseContentKind(upstreamMessage, eventType); kind != "" {
				ms := int(time.Since(turnStart).Milliseconds())
				firstActualContentMs = &ms
				firstActualContentKind = kind
				requesttiming.Mark(ctx, "ws_first_actual_content")
			}
		}
		if openai.ResponseStartsSemanticOutput(upstreamMessage, eventType) {
			tokenEventCount++
		}
		if firstTokenMs == nil && openAIWSFirstTokenEventFunc(s.openAITTFTMode(ctx))(eventType, upstreamMessage) {
			ms := int(requesttiming.Now(ctx).Sub(turnStart).Milliseconds())
			firstTokenMs = &ms
		}
		if openAIWSMessageShouldParseUsage(eventType, upstreamMessage) {
			parseOpenAIWSResponseUsageFromCompletedEvent(upstreamMessage, &usage)
			if strictSession {
				if _, observed := extractOpenAIUsageFromJSONBytes(upstreamMessage); observed {
					usageObserved = true
				}
			}
		}
		switch eventType {
		case "error", "response.failed":
			if !markOpenAICyberPolicyEvent(c, upstreamMessage, http.StatusOK, &usage) {
				MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, upstreamMessage, "")
			}
		case "response.incomplete":
			MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, upstreamMessage, "")
		default:
			if IsOpenAIRefusalStreamEvent(eventType, upstreamMessage) {
				MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, upstreamMessage, "")
			}
		}
		imageCounter.AddSSEData(upstreamMessage)

		if needModelReplace && len(mappedModelBytes) > 0 && openAIWSEventMayContainModel(eventType) && strings.Contains(trimmedData, mappedModel) {
			upstreamMessage = replaceOpenAIWSMessageModel(upstreamMessage, mappedModel, originalModel)
		}
		if s.toolCorrector != nil && openAIWSEventMayContainToolCalls(eventType) && openAIWSMessageLikelyContainsToolCalls(upstreamMessage) {
			if corrected, changed := s.toolCorrector.CorrectToolCallsInSSEBytes(upstreamMessage); changed {
				upstreamMessage = corrected
			}
		}
		if stamped, changed := createdAtStamper.Stamp(upstreamMessage, eventType); changed {
			upstreamMessage = stamped
		}
		replayCollector.AddEvent(eventType, upstreamMessage)

		var upstreamEventErr error
		if officialOpenAIResponses && bareErrorPending && (eventType == "response.completed" || eventType == "response.done") {
			// Some upstreams emit a recoverable bare error before the authoritative
			// successful terminal. Do not replace that terminal with a synthetic
			// failure or retain side effects from the superseded error.
			bareErrorPending = false
			bareErrorPayload = nil
			bareErrorMessage = ""
			invalidEncryptedTracker.clearPending()
		}
		suppressClientMessage := officialOpenAIResponses && bareErrorPending && eventType != "response.failed"
		if eventType == "error" || eventType == "response.failed" {
			errMessage := extractOpenAISSEErrorMessage(upstreamMessage)
			if errMessage == "" {
				errMessage = "upstream error event"
			}
			statusCode := openAIStreamFailureStatus(upstreamMessage, errMessage)
			shouldFailover := openAIStreamFailedEventShouldFailover(upstreamMessage, errMessage)
			if eventType == "error" {
				errCodeRaw, errTypeRaw, _ := parseOpenAIWSErrorEventFields(upstreamMessage)
				shouldFailover = openAIStreamErrorEventShouldFailover(upstreamMessage, errMessage)
				if account.Platform == PlatformGrok {
					statusCode = openAIWSErrorHTTPStatusFromRaw(errCodeRaw, errTypeRaw)
				}
				if reason, _ := classifyOpenAIWSErrorEventFromRaw(errCodeRaw, errTypeRaw, errMessage); reason == openAIWSFallbackReasonInvalidEncryptedContent {
					s.markOpenAIWSInvalidEncryptedContentLineageFromPayload(
						c, body, "ingress_ws_http_bridge_invalid_encrypted_lineage_mark", account.ID, turn, upstreamMessage,
					)
				}
			}
			if eventType == "response.failed" && isOpenAIInvalidEncryptedContentSSE(upstreamMessage, eventType) {
				s.markOpenAIWSInvalidEncryptedContentLineageFromPayload(c, body, "ingress_ws_http_bridge_invalid_encrypted_lineage_mark", account.ID, turn, upstreamMessage)
			}
			requestScopedCapacity := isOpenAIUpstreamCapacityShedEvent(upstreamMessage)
			if account.Platform == PlatformGrok && (eventType == "error" || eventType == "response.failed") {
				// SSE error events do not carry an HTTP status. The local status
				// mapper therefore defaults unknown xAI codes (for example
				// new_sensitive) to 502; classify the body as a request-scoped
				// 403 before applying status-based failover or account state.
				if isGrokContentPolicyRejection(http.StatusForbidden, upstreamMessage) {
					shouldFailover = false
				} else {
					shouldFailover = s.shouldFailoverGrokUpstreamError(statusCode, upstreamMessage)
					s.handleGrokAccountUpstreamError(ctx, account, statusCode, resp.Header, upstreamMessage)
				}
			}
			// A disconnected client needs this attempt drained for usage, not replayed,
			// even when only non-semantic heartbeats were delivered.
			if !strictSession && !preserveAgentHistory && !clientDisconnected && !wroteDownstream && shouldFailover && (turn == 1 || statusCode == http.StatusTooManyRequests) {
				if account.Platform == PlatformGrok {
					return nil, newOpenAIUpstreamFailoverError(statusCode, resp.Header, upstreamMessage, errMessage, false).WithGrokForbiddenPolicy(account)
				}
				return nil, s.newOpenAIStreamFailoverErrorWithModel(c, account, true, resp.Header.Get("x-request-id"), upstreamMessage, errMessage, mappedModel, resp.Header)
			}
			if account.Platform != PlatformGrok && !failureAccountSideEffectsApplied {
				if eventType == "response.failed" || (!officialOpenAIResponses && shouldFailover && !requestScopedCapacity) {
					failureAccountSideEffectsApplied = s.handleOpenAIWSFailureAccountSideEffects(openAIWSForwardStreamPhaseContext(ctx, wroteDownstream, upstreamMessage), account, mappedModel, resp.Header, upstreamMessage)
				}
			}
			if wroteDownstream && requestScopedCapacity && !capacityFailoverSuppressedLogged {
				logOpenAICapacityFailoverSuppressed(ctx, account, "ws_http_bridge", resp.Header.Get("x-request-id"), eventType)
				capacityFailoverSuppressedLogged = true
			}
			if eventType == "error" && !officialOpenAIResponses {
				upstreamEventErr = errors.New(errMessage)
				if account.IsGrok() && isGrokContentPolicyRejection(http.StatusForbidden, upstreamMessage) {
					upstreamEventErr = &grokContentPolicyError{message: errMessage}
				} else if scopedErr := grokRequestScopedResponseError(account, statusCode, upstreamMessage, errMessage); scopedErr != nil {
					upstreamEventErr = scopedErr
				}
			} else if eventType == "error" {
				bareErrorPending = true
				bareErrorPayload = append(bareErrorPayload[:0], upstreamMessage...)
				bareErrorMessage = errMessage
				suppressClientMessage = true
			} else {
				bareErrorPending = false
			}
		}

		// 客户端写出副本改写容量降载码：Codex 对 error/response.failed 中的
		// server_is_overloaded / slow_down 判致命并终止会话，改写后走客户端内置
		// 重试。账号状态与终止事件判定（下方 handleOpenAIWSTerminalTransientFailure）
		// 仍使用未改写的 upstreamMessage。
		clientMessage := upstreamMessage
		if eventType == "error" || eventType == "response.failed" {
			if rewritten, changed := sanitizeOpenAICapacityShedErrorCodeForClient(clientMessage); changed {
				clientMessage = rewritten
			}
			if stripped, ok := stripOpenAISafetyReviewDetailsForClient(clientMessage); ok {
				clientMessage = stripped
			}
		}
		if !clientDisconnected && !suppressClientMessage {
			isKeepalive := eventType == "keepalive"
			stageBeforeSemanticOutput := turn == 1 && account.Platform == PlatformOpenAI && !wroteDownstream
			commitStagedMessages := !stageBeforeSemanticOutput ||
				openAIStreamDataStartsClientOutput(string(clientMessage), eventType) ||
				isOpenAIWSTerminalEvent(eventType)
			if stageBeforeSemanticOutput && !commitStagedMessages && !isKeepalive {
				if pendingClientMessageBytes+int64(len(clientMessage)) > openAIFirstOutputStageMaxBytes {
					if strictSession {
						return resultWithUsage(), errors.New("upstream event staging limit exceeded")
					}
					return nil, s.newOpenAIStreamFailoverError(
						c,
						account,
						true,
						resp.Header.Get("x-request-id"),
						nil,
						"OpenAI WS HTTP bridge first-output staging limit exceeded",
						resp.Header,
					)
				}
				pendingClientMessages = append(pendingClientMessages, append([]byte(nil), clientMessage...))
				pendingClientMessageBytes += int64(len(clientMessage))
			} else {
				// Keep the client connection alive without committing this attempt
				// or exposing its staged lifecycle metadata.
				var messages [][]byte
				if !isKeepalive {
					messages = pendingClientMessages
					pendingClientMessages = nil
					pendingClientMessageBytes = 0
				}
				messages = append(messages, clientMessage)
				for _, message := range messages {
					if err := writeClientMessage(message); err != nil {
						if isOpenAIWSClientDisconnectError(err) {
							clientDisconnected = true
							startDrain()
							closeStatus, closeReason := summarizeOpenAIWSReadCloseError(err)
							logOpenAIWSModeInfo(
								"ingress_ws_http_bridge_client_disconnected_drain account_id=%d turn=%d close_status=%s close_reason=%s",
								account.ID,
								turn,
								closeStatus,
								truncateOpenAIWSLogValue(closeReason, openAIWSHeaderValueMaxLen),
							)
							break
						}
						return nil, wrapOpenAIWSIngressTurnError(
							"write_client",
							fmt.Errorf("write client websocket event: %w", err),
							wroteDownstream,
						)
					}
					if !isKeepalive {
						wroteDownstream = true
					}
					if preserveOAuthOutput {
						deliveredOutput.delivered(message)
						replayCollector.overflow = replayCollector.overflow || deliveredOutput.overflow
					}
				}
			}
		}
		if !clientDisconnected && !suppressClientMessage {
			markOpenAIWSClientVisibleFailure(c, eventType, upstreamMessage)
		}

		if upstreamEventErr != nil {
			return resultWithUsage(), upstreamEventErr
		}
		if account.IsGrok() && eventType == "response.failed" && isGrokContentPolicyRejection(http.StatusForbidden, upstreamMessage) {
			return resultWithUsage(), &grokContentPolicyError{message: extractOpenAISSEErrorMessage(upstreamMessage)}
		}
		if isOpenAIWSTerminalEvent(eventType) && !bareErrorPending {
			if eventType == "response.failed" {
				upstreamTerminalEvent = "response.failed"
			} else {
				upstreamTerminalEvent = s.handleOpenAIWSTerminalTransientFailure(ctx, account, mappedModel, resp.Header, upstreamMessage)
			}
			terminalEventCount++
			firstTokenMsValue := -1
			if firstTokenMs != nil {
				firstTokenMsValue = *firstTokenMs
			}
			logOpenAIWSModeInfo(
				"ingress_ws_http_bridge_turn_completed account_id=%d turn=%d response_id=%s payload_bytes=%d duration_ms=%d events=%d token_events=%d terminal_events=%d first_event=%s last_event=%s first_token_ms=%d client_disconnected=%v",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(responseID, openAIWSIDValueMaxLen),
				payloadBytes,
				requesttiming.Now(ctx).Sub(turnStart).Milliseconds(),
				eventCount,
				tokenEventCount,
				terminalEventCount,
				truncateOpenAIWSLogValue(firstEventType, openAIWSLogValueMaxLen),
				truncateOpenAIWSLogValue(lastEventType, openAIWSLogValueMaxLen),
				firstTokenMsValue,
				clientDisconnected,
			)
			return resultWithUsage(), nil
		}
	}
	if bareErrorPending {
		if finalizeErr := finalizeBareError(); finalizeErr != nil {
			return resultWithUsage(), finalizeErr
		}
		if scanErr := scanner.Err(); scanErr != nil {
			return resultWithUsage(), fmt.Errorf("read upstream http bridge stream after error event: %w", scanErr)
		}
		return resultWithUsage(), errors.New(bareErrorMessage)
	}
	reportIncomplete := func() {
		if clientDisconnected || !wroteDownstream || upstreamTerminalEvent != "" {
			return
		}
		upstreamTerminalEvent = "response.failed"
		frame := buildOpenAIWSHTTPBridgeFailedEvent(responseID, originalModel, createdAtStamper.Value(), []byte(`{"error":{"code":"`+OpenAIWSSSEIncompleteCode+`","type":"upstream_error"}}`), "Upstream stream ended before completion")
		if writeClientMessage(frame) == nil {
			markOpenAIWSClientVisibleFailure(c, "response.failed", frame)
		}
	}
	if err := scanner.Err(); err != nil {
		streamErr := fmt.Errorf("read upstream http bridge stream: %w", err)
		if upstreamCtx.Err() != nil {
			return resultWithUsage(), context.Cause(upstreamCtx)
		}
		if !clientDisconnected {
			if resetErr, handled := handleOpenAIHTTP2PeerReset(c, account, resp.Header.Get("x-request-id"), err, writeClientMessage); handled {
				upstreamTerminalEvent = "response.failed"
				return resultWithUsage(), resetErr
			}
		}
		if !strictSession && turn == 1 && !clientDisconnected && !wroteDownstream {
			return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, streamErr, true)
		}
		reportIncomplete()
		return resultWithUsage(), streamErr
	}
	terminalErr := errors.New("upstream http bridge stream ended before terminal event")
	if sawDone {
		terminalErr = errors.New("upstream http bridge stream sent [DONE] before terminal event")
	}
	if !strictSession && turn == 1 && !clientDisconnected && !wroteDownstream {
		return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, terminalErr, true)
	}
	reportIncomplete()
	return resultWithUsage(), terminalErr
}

func resolveGrokWSCacheIdentity(c *gin.Context, account *Account, seedPayload, currentPayload []byte, originalModel string) (string, error) {
	// Same exclusions as resolveGrokCacheIdentity. Do not reparse and
	// normalize the conversation seed when cache routing is inapplicable.
	if getAPIKeyIDFromContext(c) <= 0 || isOpenAIResponsesCompactPath(c) {
		return "", nil
	}
	body, err := prepareOpenAIWSHTTPBridgeBody(account, seedPayload)
	if err != nil {
		return "", err
	}
	upstreamModel := resolveGrokWSUpstreamModel(account, currentPayload, originalModel)
	body, err = patchGrokResponsesBody(body, upstreamModel)
	if err != nil {
		return "", err
	}
	return resolveGrokCacheIdentity(c, body, "", upstreamModel), nil
}

func resolveGrokWSUpstreamModel(account *Account, body []byte, originalModel string) string {
	upstreamModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	originalModel = strings.TrimSpace(originalModel)
	// Shared ingress has already applied channel and account mappings when the
	// body model differs from the client-facing model. Only resolve from the
	// original model when the body still carries that original value.
	if account != nil && originalModel != "" && (upstreamModel == "" || upstreamModel == originalModel) {
		if mappedModel := normalizeOpenAIModelForUpstream(account, account.GetMappedModel(originalModel)); mappedModel != "" {
			upstreamModel = mappedModel
		}
	}
	if upstreamModel == "" {
		upstreamModel = grokDefaultResponsesModel
	}
	return upstreamModel
}

// Retain the pre-adaptive accessor for frozen-source regression harnesses.
//
//nolint:unused // Retained for build-tagged regression and historical source compatibility.
func (s *OpenAIGatewayService) openAIWSHTTPBridgeThresholdBytes() int64 {
	threshold, _ := s.openAIWSHTTPBridgeThreshold(nil)
	return threshold
}

// compactOpenAIWSHTTPBridgeAdditionalToolsIDs gives a WebSocket frame that the
// HTTP bridge forwards upstream over HTTP the same additional_tools id
// compaction an OAuth HTTP request gets in
// normalizeOpenAIResponsesCompatibilityBodyWithOptions. WebSocket frames keep
// the client's ids; once bridged, the frame is an HTTP request again.
func compactOpenAIWSHTTPBridgeAdditionalToolsIDs(account *Account, body []byte) ([]byte, error) {
	if account == nil || !account.IsOpenAI() || !account.IsOpenAIOAuthLike() {
		return body, nil
	}
	next, changed, err := normalizeCodexAdditionalToolsIDsBody(body)
	if err != nil {
		return body, err
	}
	if !changed {
		return body, nil
	}
	return next, nil
}
