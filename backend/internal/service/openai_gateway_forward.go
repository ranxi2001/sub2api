package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requesttiming"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// normalizeOpenAIResponsesNamespaces keeps initial routing and a late WS-to-HTTP
// fallback on the same namespace policy, including validation and response names.
func normalizeOpenAIResponsesNamespaces(c *gin.Context, account *Account, body []byte, transport OpenAIUpstreamTransport, passthroughEnabled, compactPath bool) ([]byte, error) {
	var err error
	if shouldFlattenOpenAIResponsesNamespaces(account, transport, passthroughEnabled, compactPath) {
		body, err = flattenOpenAIResponsesNamespaces(c, body)
		if err != nil {
			setOpsUpstreamError(c, http.StatusBadRequest, err.Error(), "")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
				"type": "invalid_request_error", "message": err.Error(), "param": "tools",
			}})
			return nil, err
		}
	}
	if shouldStripOpenAIResponsesInputNamespaces(account, transport, passthroughEnabled) {
		keepToolCallNamespaces := shouldKeepOpenAIResponsesToolCallNamespaces(
			account, transport, passthroughEnabled, compactPath, body,
		)
		body, err = stripOpenAIResponsesInputNamespacesForEndpoint(body, keepToolCallNamespaces, compactPath)
		if err != nil {
			setOpsUpstreamError(c, http.StatusBadRequest, err.Error(), "")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
				"type": "invalid_request_error", "message": err.Error(), "param": "input",
			}})
			return nil, err
		}
	}

	return body, nil
}

func accountUsesPrismBrowser(account *Account, cfg *config.Config) bool {
	return accountHasPrismBrowser(account) && cfg != nil && cfg.Gateway.PrismBrowser.Enabled
}

func accountHasPrismBrowser(account *Account) bool {
	if account.RequiresFixedEgress() {
		return false
	}
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeOAuth || account.IsShadow() {
		return false
	}
	enabled, _ := account.Extra["openai_prism_browser"].(bool)
	return enabled
}

func (s *OpenAIGatewayService) prismBrowserGloballyEnabled(ctx context.Context) bool {
	if s == nil || s.settingService == nil {
		return s != nil && s.cfg != nil && s.cfg.Gateway.PrismBrowser.Enabled
	}
	return s.settingService.GetPrismBrowserRuntime(ctx).Enabled
}

func (s *OpenAIGatewayService) excelBPSGloballyEnabled(ctx context.Context) bool {
	if s == nil || s.settingService == nil {
		return true
	}
	enabled, err := s.settingService.GetProtocolFeatureEnabled(ctx, SettingKeyExcelBPSEnabled)
	return err == nil && enabled
}

func prismBrowserResponsesURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, "/responses") {
		return base
	}
	return base + "/responses"
}

// openAIClientModelFromContext keeps the model exposed to the client separate
// from the model that the request body was rewritten to for routing. Composite
// routes and API-key model policies store the original public model in the
// request context before changing body.model. Forward must retain that value
// when it later parses the rewritten body, otherwise Responses SSE events can
// echo the provider model back to the client.
func openAIClientModelFromContext(ctx context.Context, fallback string) string {
	if model, ok := RequestedPublicModelFromContext(ctx); ok {
		return model
	}
	return strings.TrimSpace(fallback)
}

// Forward forwards request to OpenAI API
func (s *OpenAIGatewayService) Forward(ctx context.Context, c *gin.Context, account *Account, body []byte) (result *OpenAIForwardResult, resultErr error) {
	APIKeyGroupFailoverFromContext(ctx).beginUpstreamAttempt() // discard prior account's evidence before local checks
	resetGroupFailoverCompletion(c)                            // including a same-account retry in the same Gin context
	if err := account.ValidateInitialProxy(); err != nil {
		return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, err, false)
	}
	if !accountAllowedByAPIKeyGroup(ctx, account) {
		return nil, markOpenAIInitialAdmissionError(denyOpenAITurn("group_membership_changed"))
	}
	portable := OpenAIWSAgentRecoveryCanRetry(ctx) && !OpenAIAgentRecoveryNoReplay(ctx) && codexWSAnchorFromContext(ctx) == nil
	if original, ok := ctx.Value(openAIWSHandshakeClientSourceKey{}).(bool); ok {
		if s.openAILegacyCompatibility() {
			original, _ = ctx.Value(openAIWSFullHistoryClientSourceKey{}).(bool)
		}
		portable = portable && original
	}
	// A client veto is final. A positive decision still requires checking the current body.
	ctx = context.WithValue(ctx, openAIWSHandshakeReplayKey{}, portable && s.openAIWSAccountReplayPayloadPortable(body))
	if account.gatewayProtocolsPending() {
		view, err := s.gatewayProtocolAccount(ctx, account, "openai", gatewayProtocolBodyModel(body))
		if err != nil {
			return nil, err
		}
		account = view
	}
	snapshot := openAIAgentRecoveryFromContext(ctx)
	frozen, _ := ctx.Value(deepSeekFrozenCatalogKey{}).(bool)
	protected := account.Platform != PlatformDeepseek && snapshot.preservesHistory()
	if protected && !frozen {
		frozen = hasDeepSeekCatalog(snapshot.replaySource)
	}
	if err := checkDeepSeekCatalog(body, deepSeekCatalogKinds{}, isOpenAIResponsesLiteHeader(c.GetHeader(responsesLiteHeader)), protected, frozen); err != nil {
		return nil, rejectGatewayRequest(c, writeResponsesError, err.Error(), err)
	}
	if err := s.checkDeepSeekChatBridge(ctx, c, account, body, APIProtocolResponses, ""); err != nil {
		return nil, rejectGatewayRequest(c, writeResponsesError, err.Error(), err)
	}
	ctx = s.withOAuth429Routing(ctx, gjson.GetBytes(body, "model").String(), IsOpenAIResponsesCompactPath(c))
	preparedCtx, preparedBody, prepareErr := s.prepareOpenAIAgentOAuthReplayForTransport(ctx, account, body, GetOpenAIClientTransport(c) != OpenAIClientTransportWS)
	if prepareErr != nil {
		return nil, prepareErr
	}
	ctx, body = preparedCtx, preparedBody

	defer func() {
		if result != nil && c != nil {
			result.AuthConnectionID = c.GetString("openai_auth_connection_id")
			s.attributeRegionalConnectionResult(ctx, c, account, result)
		}
	}()
	admittedCtx, admissionErr := s.beginPriorityLatencyTurn(ctx, c, account, gjson.GetBytes(body, "model").String())
	if admissionErr != nil {
		return nil, admissionErr
	}
	ctx = admittedCtx
	endpoint := openAIResponsesUpstreamEndpoint
	if IsOpenAIResponsesCompactPath(c) {
		endpoint += "/compact"
	}
	ctx = WithObservationRequestEffort(ctx, body)
	ctx, errorScope := withPriorityAttemptScope(ctx, gjson.GetBytes(body, "model").String(), endpoint)
	defer func() { errorScope.finish(result) }()
	ctx = s.withOpenAIHTTPBudget(ctx, c)
	var finishMeter func(*OpenAIForwardResult, error) error
	var meterErr error
	if s.regionalMetering != nil || (s.cfg != nil && s.cfg.Runtime.RegionalAuthFile != "") {
		APIKeyGroupFailoverFromContext(ctx).Close() // durable regional hold cannot migrate
	}
	ctx, finishMeter, meterErr = s.beginRegionalMeter(ctx, c, account, body)
	if meterErr != nil {
		return nil, meterErr
	}
	if regionalMeterAttemptFrom(ctx) != nil && c.Request != nil {
		c.Request = c.Request.WithContext(ctx)
	}
	defer func() { resultErr = regionalMeterFinishForward(ctx, result, resultErr, finishMeter) }()
	ctx = s.withRequestTimezoneEgress(ctx, account)
	if r := openAIAgentRecoveryFromContext(ctx); r == nil || !r.omittedHistory {
		body = s.normalizeRequestTimezone(ctx, account, body, "http")
	}
	if astraSchedulingAppliesToRequest(s.cfg.AstraRouting(ctx), account, gjson.GetBytes(body, "model").String(), getOpenAIGroupIDFromContext(c)) {
		if err := s.checkAstraSchedulingRoute(ctx, account); err != nil {
			return nil, err
		}
	}
	defer func() {
		outcome := "success"
		if resultErr != nil {
			outcome = "failed"
		}
		disconnected := result != nil && result.ClientDisconnect
		if disconnected {
			outcome = "client_disconnected"
		}
		requesttiming.Outcome(ctx, outcome, disconnected)
	}()
	defer requesttiming.Observe(ctx, "forward_attempt")()
	// Staged files are owned by the bridge, not the ordinary Files account.
	// Apply account admission here and check the actual per-turn payload below.
	var latest *Account
	if openaivideo.File(ctx) != nil {
		latest, admissionErr = s.admitOpenAITurn(ctx, c, account, extractOpenAICodexTicketModel(body))
	} else {
		latest, admissionErr = s.admitOpenAITurn(ctx, c, account, extractOpenAICodexTicketModel(body), body)
	}
	if admissionErr != nil {
		if errors.Is(admissionErr, errExcelOAuthRouteUnavailable) {
			return nil, writeExcelOAuthRouteError(c)
		}
		return nil, markOpenAIInitialAdmissionError(admissionErr)
	}
	account = openAIAccountForRequest(ctx, latest, account, APIProtocolResponses, gjson.GetBytes(body, "model").String())
	body = normalizeQwenRequestEffort(account, body, "", "reasoning.effort")
	if err := CheckUpstreamModeration(ctx, c, account); err != nil {
		return nil, err
	}
	if err := s.checkOpenAIAgentRecoveryDispatch(ctx, c, account, body); err != nil {
		return nil, err
	}
	if openaivideo.File(ctx) != nil {
		return s.forwardOpenAICodexVideoRead(ctx, c, account, body)
	}
	ctx = withOpenAITransportRoute(ctx, "http", "native", "", "")
	body = filterDeepSeekRequest(body, account)
	defer beginNativeSearchObservation(ctx, c, account)()
	ClearActualOpenAIUpstreamEndpoint(c)
	// A failed account attempt must not leave a bypass reason on a later BPS response.
	c.Writer.Header().Del("X-Codex2API-Basispoints-Bypass")
	c.Writer.Header().Del("X-Codex2API-Upstream")
	if shouldForwardOpenAIResponsesViaChatCompletions(account, body) {
		SetActualOpenAIUpstreamEndpoint(c, "/v1/chat/completions")
	}
	// Codex can send a catalog placeholder of "none". Apply the account's
	// existing omission policy before GPT-6.3 validates the outbound effort.
	codexClient := openai.IsCodexOfficialClientByHeaders(c.GetHeader("User-Agent"), c.GetHeader("originator"))
	forcedEffort, _ := ctx.Value(apiKeyForcedReasoningEffortContextKey{}).(string)
	filterBeforeValidation := account.IsOpenAIApiKey() && codexClient && forcedEffort == "" && GetOpenAIClientTransport(c) != OpenAIClientTransportWS
	if filterBeforeValidation {
		filtered, err := filterOpenAIResponsesNoneReasoningEffortForAccount(account, body)
		if err != nil {
			return nil, err
		}
		body = filtered
	}
	if account.IsOpenAI() {
		requested := gjson.GetBytes(body, "model").String()
		compact := isOpenAIResponsesCompactPath(c) && !shouldForwardOpenAIResponsesViaRawChatCompletions(account)
		model := resolveOpenAIAccountUpstreamModelForRequest(account, requested, compact)
		if compact {
			if fallback := s.resolveOpenAICompactFallbackModel(account, requested); fallback != "" {
				model = fallback
			}
		}
		normalized, err := normalizeGPT63ResponsesRequest(body, model)
		if err != nil {
			if StopOpenAICompactSSEKeepaliveCommitted(c) || (c.Writer.Written() && strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream")) {
				MarkResponseCommitted(c)
				writeOpenAICompactSSEFailureMessage(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			} else {
				writeOpenAIResponsesFallbackError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			}
			return nil, err
		}
		body = normalized
	}
	if !filterBeforeValidation {
		filtered, err := filterOpenAIResponsesNoneReasoningEffortForAccount(account, body)
		if err != nil {
			return nil, err
		}
		body = filtered
	}
	clearGrokResponsesClientToolMapping(c)
	clearOpenAIResponsesClientToolMapping(c)
	clearOpenAIResponsesNamespaceNames(c)
	setCodexToolNameReverse(c, nil)
	var projectionErr error
	ctx, body, projectionErr = s.prepareOpenAI409HTTPProjection(ctx, c, account, body)
	if projectionErr != nil {
		return nil, projectionErr
	}
	if projected := openAIAgentRecoveryFromContext(ctx); projected != openAIAgentRecoveryFromContext(c.Request.Context()) {
		// Response observers use gin's context, while final send checks use ctx.
		// Both must see the same delivery fence for this attempt. Restore only
		// the recovery value afterwards, keeping unrelated context additions.
		originalRecovery := openAIAgentRecoveryFromContext(c.Request.Context())
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), openAIAgentRecoveryContextKey{}, projected))
		defer func() {
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), openAIAgentRecoveryContextKey{}, originalRecovery))
		}()
	}
	if _, err := s.prepareCodexAccountIdentitySource(ctx, c, account); err != nil {
		return nil, err
	}
	startTime := requesttiming.Now(ctx)
	// Record the pre-forward wait for the usage log without changing the
	// forward-scope Duration/FirstTokenMs used by scheduling and ops.
	defer func() {
		if result != nil {
			applyOpenAIQueueTiming(result, openAIIngressStart(ctx), startTime, startTime, "http_ingress_responses", "pre_final_forward")
		}
	}()
	// 固定渠道映射后的请求级 canonical body；账号 normalize/strip 不得改写跨 failover hint。
	canonicalImageIntentBody := body

	restrictionResult := s.detectCodexClientRestriction(c, account, body)
	apiKeyID := getAPIKeyIDFromContext(c)
	wsDecision := s.getOpenAIWSProtocolResolver().Resolve(account)
	// 仅允许 WS 入站请求走 WS 上游，避免出现 HTTP -> WS 协议混用。
	wsDecision = resolveOpenAIWSDecisionByClientTransport(wsDecision, GetOpenAIClientTransport(c))
	// 执行作用域必须取自客户端原始身份：后面的账号 namespace 改写与指纹收敛会改掉
	// 请求体里的 client_metadata / prompt_cache_key，用改写后的值取键会让不同会话
	// 落到同一个键，也会与 WS 接入路径按原始报文算出的键对不上。
	// 仅在真正走 WSv2 上游时解析作用域，避免 HTTP 路径反复扫描大请求体。
	var wsExecutionScope string
	if wsDecision.Transport == OpenAIUpstreamTransportResponsesWebsocketV2 ||
		s.resolveOpenAIHTTPWSSSEDecision(c, account, body, s.getOpenAIWSProtocolResolver().Resolve(account)).Transport == OpenAIUpstreamTransportResponsesWebsocketV2 {
		wsExecutionScope, _ = resolveOpenAIWSExecutionScope(c, body, apiKeyID)
	}
	logCodexCLIOnlyDetection(ctx, c, account, apiKeyID, restrictionResult, body)
	if restrictionResult.Enabled && !restrictionResult.Matched {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
		c.JSON(http.StatusForbidden, gin.H{
			"error": gin.H{
				"type":    "forbidden_error",
				"message": CodexClientRestrictionMessage(restrictionResult),
			},
		})
		return nil, errors.New("codex_cli_only restriction: only codex official clients are allowed")
	}

	modelForBPS := gjson.GetBytes(body, "model").String()
	if err := s.checkControlledRoute(ctx, c, account, modelForBPS); err != nil {
		return nil, err
	}
	if account.IsSIWCEnabled() {
		return s.forwardSIWC(ctx, c, account, body, startTime)
	}
	if !account.IsExcelOAuth() && account.IsPrismBrowserEnabledForModel(modelForBPS) && s.prismBrowserGloballyEnabled(ctx) {
		if account.OpenAIRequestProxyEnabled() {
			return nil, writeOpenAIRequestProxyError(c, "openai_proxy_route_unsupported", "Request proxy routing is unavailable for Prism")
		}
		return s.forwardPrismBrowser(withOpenAITransportMode(ctx, "prism_browser"), c, account, body, startTime)
	}
	if c.GetBool(bpsAccountProbeRequiredContextKey) &&
		(!account.IsExcelBPSEnabledForModel(modelForBPS) || account.excelBPSNativeFallbackReason(body) != "") {
		return nil, errors.New("bps probe path is unavailable")
	}
	if account.IsExcelBPSEnabledForModel(modelForBPS) && s.excelBPSGloballyEnabled(ctx) {
		return s.forwardExcelBPS(withOpenAITransportMode(ctx, "bps"), c, account, body, startTime)
	}
	proxyCtx, releaseProxy, proxyErr := s.beginOpenAIRequestProxy(ctx, c, account)
	if proxyErr != nil {
		return nil, proxyErr
	}
	defer releaseProxy()
	ctx = proxyCtx

	if account.IsOpenAIOAuthLike() {
		stripped, changed, stripErr := stripOpenAICodexUnsupportedWebSearchFields(body)
		if stripErr != nil {
			return nil, fmt.Errorf("strip unsupported Codex web search fields: %w", stripErr)
		}
		if changed {
			body = stripped
		}
	}

	// The SDK adapter owns Lite declarations, custom tools, replay item IDs,
	// namespaces and compaction. Do not lower them to generic OpenAI API shapes.
	if account.IsCopilotSDKEnabled() {
		body, _ = apicompat.ApplyCodexLegacyContext(ctx, body)
		view := newOpenAIRequestView(body)
		SetActualOpenAIUpstreamEndpoint(c, openAIResponsesUpstreamEndpoint)
		return s.forwardOpenAIPassthrough(ctx, c, account, body, body, view.Model, false,
			extractOpenAIReasoningEffortFromBody(body, view.Model), view.Stream, startTime)
	}

	normalizedBody, normalized, err := normalizeOpenAICodexCompactReasoningEffortForAccount(c, account, body)
	if err != nil {
		return nil, err
	}
	if normalized {
		body = normalizedBody
	}
	bodyValidated := isOpenAIRequestBodyJSONValidated(c)
	var legacyMaxOutputTokens int
	legacyIngressBody, legacyIngressChanged, legacyIngressErr := normalizeResponsesLegacyIngressValidated(body, bodyValidated, legacyResponsesIngressOptions{
		minOutputTokens:         configuredMinOutputTokens(s.cfg),
		originalMaxOutputTokens: &legacyMaxOutputTokens,
	})
	if legacyIngressErr != nil {
		return nil, rejectGatewayRequest(c, writeResponsesError, legacyIngressErr.Error(), legacyIngressErr)
	}
	if legacyIngressChanged {
		body = legacyIngressBody
	}
	if account.IsOpenAI() {
		cleaned, _, cleanErr := dropOpenAIPlaceholderTools(body)
		if cleanErr != nil {
			return nil, cleanErr
		}
		body = cleaned
	}
	// 在分流到 passthrough / Codex transform / 原生 ChatCompletions 之前统一修正
	// 显式为 null 的工具 Schema type，否则 upstream 的 400 会被归一成可重试的 502，
	// 同一份坏定义在账号池里反复重放。
	if sanitizedToolBody, toolSchemaSanitized, toolSchemaErr := sanitizeOpenAIResponsesToolSchemasForPlatform(body, account.Platform); toolSchemaErr != nil {
		return nil, toolSchemaErr
	} else if toolSchemaSanitized {
		body = sanitizedToolBody
	}
	if account.IsOpenAIOAuthLike() {
		reasoningBody, reasoningChanged, reasoningErr := normalizeOpenAIResponsesReasoningMode(body, account.GetMappedModel(gjson.GetBytes(body, "model").String()))
		if reasoningErr != nil {
			return nil, fmt.Errorf("normalize OpenAI Responses reasoning.mode: %w", reasoningErr)
		}
		if reasoningChanged {
			body = reasoningBody
		}
	}
	responsesLite := account.IsOpenAI() && isOpenAIResponsesLiteHeader(c.GetHeader(responsesLiteHeader))
	if responsesLite {
		liteBody, changed, liteErr := normalizeOpenAIResponsesLitePayloadForAccount(body, account)
		if liteErr != nil {
			param := "tools"
			var validationErr *openAIResponsesLiteValidationError
			if errors.As(liteErr, &validationErr) {
				param = validationErr.param
			}
			setOpsUpstreamError(c, http.StatusBadRequest, liteErr.Error(), "")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
				"type": "invalid_request_error", "message": liteErr.Error(), "param": param,
			}})
			return nil, liteErr
		}
		if changed {
			body = liteBody
		}
	}
	wsDecision = s.getOpenAIWSProtocolResolver().Resolve(account)
	// HTTP SSE may opt into the native WS pool on ordinary OAuth accounts.
	wsDecision = s.resolveOpenAIHTTPWSSSEDecision(c, account, body, wsDecision)
	if account.OpenAIRequestProxyEnabled() {
		wsDecision = openAIWSHTTPDecision("request_proxy_requires_http")
	}
	if openAIAgentRecoveryBound(ctx) {
		// The observation was made at an actual HTTP send. Preserve that wire
		// instead of letting a later WS preference change its continuation.
		wsDecision = openAIWSHTTPDecision("encrypted_agent_continuation")
	}
	accelerateHTTPSSE := wsDecision.Reason == openAIOAuthWSSSEAccelerationReason
	var anchorFinish func(*OpenAIForwardResult, error)
	if !openAIAgentRecoveryBound(ctx) && !account.OpenAIRequestProxyEnabled() {
		anchorCtx, finish, anchorErr := s.prepareCodexWSAnchor(ctx, c, account, body)
		if anchorErr != nil {
			return nil, anchorErr
		}
		anchorFinish = finish
		if anchorFinish != nil {
			ctx = anchorCtx
			defer func() { anchorFinish(result, resultErr) }()
			wsDecision = OpenAIWSProtocolDecision{Transport: OpenAIUpstreamTransportResponsesWebsocketV2, Reason: "private_astra_ws_anchor"}
		}
	}
	if mode := controlledMode(ctx); mode != nil {
		switch mode.channel {
		case "native_http":
			if anchorFinish != nil {
				return nil, errors.New("controlled HTTP experiment cannot use a WS anchor")
			}
			wsDecision = openAIWSHTTPDecision("controlled_experiment_http")
		case "native_ws":
			if wsDecision.Transport != OpenAIUpstreamTransportResponsesWebsocketV2 {
				return nil, errors.New("controlled WS experiment cannot fall back to HTTP")
			}
		}
	}

	passthroughEnabled := account.IsOpenAIPassthroughEnabled() && !openAI409UsesNativeAPIKey(ctx, account)
	compactPath := isOpenAIResponsesCompactPath(c)
	body, err = normalizeOpenAIResponsesNamespaces(c, account, body, wsDecision.Transport, passthroughEnabled, compactPath)
	if err != nil {
		return nil, err
	}

	// Both native Responses and the Chat bridge must see the same history,
	// including when the next request is itself another compaction.
	if !passthroughEnabled && !compactPath && (isDeepSeekResponsesUpstream(account, modelForBPS) ||
		(account.IsDeepseek() && account.GetAPIProtocol() == APIProtocolChatCompletions)) {
		body, err = replayDeepSeekCompaction(body)
		if err != nil {
			return nil, rejectGatewayRequest(c, writeResponsesError, err.Error(), err)
		}
	}

	nativeCNResponses := account.UsesNativeCNResponses()
	// 先判定是否要走 Chat fallback：fallback 会自己从原始 body 重新计算 custom /
	// tool_search / namespace 工具并正确还原 custom_tool_call。若这里先做 client-tool
	// adaptation 把顶层 custom 改写成 function，再进 fallback 时回程查不到 custom
	// 映射，会把 custom_tool_call 降级成 function_call（Codex 判 unsupported call）。
	// 因此进入 fallback 的请求必须跳过 adaptation。
	if shouldAdaptDeepSeekResponsesClientTools(account, body, compactPath) {
		adaptedBody, mapping, adaptErr := adaptOpenAIResponsesClientTools(body)
		if adaptErr != nil {
			return nil, fmt.Errorf("adapt DeepSeek Responses client tools: %w", adaptErr)
		}
		body = adaptedBody
		setOpenAIResponsesClientToolMapping(c, mapping)
	}

	originalBody := body
	requestView := newOpenAIRequestView(body)
	rememberOpenCodeInboundSessionFromView(c, requestView)
	reqModel, reqStream, promptCacheKey := requestView.Model, requestView.Stream, requestView.PromptCacheKey
	originalModel := openAIClientModelFromContext(ctx, reqModel)

	if account.Platform == PlatformGrok {
		return s.forwardGrokResponses(ctx, c, account, body, originalModel, reqStream, startTime)
	}

	preserveReasoningID := account.IsOpenAIApiKey() && (compactPath || requestView.StoreIsFalse) && s.settingService.IsOpenAIPreserveReasoningIDEnabled(ctx)
	if account.IsOpenAIApiKey() {
		if recovery := openAIAgentRecoveryFromContext(ctx); recovery != nil && recovery.omittedHistory {
			prepared, prepareErr := prepareOpenAI409APIKeyReplay(ctx, body, responsesLite)
			if prepareErr != nil {
				return nil, prepareErr
			}
			body, originalBody = prepared, prepared
		}
		if normalized, changed, normalizeErr := normalizeOpenAIParallelToolCallsWithoutTools(body, responsesLite); normalizeErr != nil {
			return nil, normalizeErr
		} else if changed {
			body = normalized
			originalBody = normalized
		}
		opts := openAIResponsesCompatibilityOptions{
			Compact:             compactPath,
			PreserveInput:       s.preserveOpenAIAgentHistory(body),
			PreserveReasoningID: preserveReasoningID,
		}
		if normalized, changed, normalizeErr := normalizeOpenAIAPIKeyStoreFalseReasoningReplay(body, opts); normalizeErr != nil {
			return nil, normalizeErr
		} else if changed {
			body = normalized
			originalBody = normalized
		}
		{
			requestView = newOpenAIRequestView(body)
			reqModel, reqStream, promptCacheKey = requestView.Model, requestView.Stream, requestView.PromptCacheKey
			originalModel = openAIClientModelFromContext(ctx, reqModel)
		}
	}

	if (isOpenAINativeCompactionV2(c) && shouldForwardDeepSeekResponsesCompactViaChatCompletions(account, body)) ||
		shouldForwardDeepSeekResponsesLiteViaChatCompletions(account, body) {
		return s.forwardResponsesViaRawChatCompletions(ctx, c, account, body, startTime)
	}
	// 上游协议统一由 resolveUpstreamProtocol 判定（按模型分流时带上游模型目录）。OpenAI API Key 账号只会落到
	// Responses / Chat Completions，上面的归一化对两条路径都生效。
	routingModel := upstreamRoutingModel(account, body, "")
	if account.IsOpenCodeGo() && IsOpenCodeUnsupportedModel(routingModel) {
		return nil, writeOpenCodeUnsupportedModelError(c, false, routingModel)
	}
	switch s.resolveUpstreamProtocolFor(ctx, account, APIProtocolResponses, routingModel) {
	case APIProtocolAnthropic:
		// Responses 客户端 × Anthropic 上游：转成 Anthropic 请求走原生端点。不能落到
		// raw-CC 分支——其 URL 构造会把 anthropic base 当 CC base 用。
		// 账号映射未命中时以去除首尾空白的请求模型兜底，计费名与上游模型名一致。
		// File binding can normalize the legacy body before an account is selected.
		if legacyMaxOutputTokens == 0 {
			if ref, ok := ctx.Value(deepseekReferencesKey{}).(deepseekReferences); ok {
				legacyMaxOutputTokens = ref.legacyMaxOutputTokens
			}
		}
		// Undo only the floor applied to a legacy Chat limit and preserve later caps.
		floor := configuredMinOutputTokens(s.cfg)
		if legacyMaxOutputTokens > 0 && gjson.GetBytes(body, "max_output_tokens").Int() == int64(floor) {
			body, err = sjson.SetBytes(body, "max_output_tokens", legacyMaxOutputTokens)
			if err != nil {
				return nil, fmt.Errorf("restore legacy Responses token limit: %w", err)
			}
		}
		return s.forwardResponsesViaNativeAnthropic(ctx, c, account, body, reqModel)
	case APIProtocolChatCompletions:
		return s.forwardResponsesViaRawChatCompletions(ctx, c, account, body, startTime)
	}
	SetActualOpenAIUpstreamEndpoint(c, openAIResponsesUpstreamEndpoint)
	if account.IsOpenAI() && (account.IsOpenAIApiKey() || account.IsOpenAIOAuthLike()) {
		if !s.preserveOpenAIAgentHistory(body) {
			normalizedReasoningBody, reasoningChanged, reasoningErr := normalizeOpenAIResponsesReasoningContentReplayWithInput(body, requestView.Input, shouldNormalizeOpenAIResponsesReasoningContentReplay(account))
			if reasoningErr != nil {
				return nil, fmt.Errorf("normalize OpenAI Responses reasoning content replay: %w", reasoningErr)
			}
			if reasoningChanged {
				body = normalizedReasoningBody
				originalBody = normalizedReasoningBody
				requestView = newOpenAIRequestView(normalizedReasoningBody)
				reqModel, reqStream, promptCacheKey = requestView.Model, requestView.Stream, requestView.PromptCacheKey
				originalModel = openAIClientModelFromContext(ctx, reqModel)
			}
		}
		sanitizedBody, changed, sanitizeErr := sanitizeOpenAIResponsesInputItemIDsWithInput(body, requestView.Input)
		if sanitizeErr != nil {
			return nil, fmt.Errorf("sanitize OpenAI Responses input item IDs: %w", sanitizeErr)
		}
		if changed {
			body = sanitizedBody
			originalBody = sanitizedBody
			requestView = newOpenAIRequestView(sanitizedBody)
			reqModel, reqStream, promptCacheKey = requestView.Model, requestView.Stream, requestView.PromptCacheKey
			originalModel = openAIClientModelFromContext(ctx, reqModel)
		}
	}

	compatMessagesBridge := isOpenAICompatMessagesBridgePromptCacheKey(requestView.PromptCacheKey) ||
		bytes.Contains(body, []byte(openAICompatClaudeCodeTodoGuardMarker))
	setOpenAICompatMessagesBridgeContext(c, compatMessagesBridge)

	isCodexCLI := codexClient || (s.cfg != nil && s.cfg.Gateway.ForceCodexCLI)
	codexImageGenerationExplicitToolPolicy := codexImageGenerationExplicitToolPolicyAllow
	if isCodexCLI {
		codexImageGenerationExplicitToolPolicy = account.CodexImageGenerationExplicitToolPolicy()
	}
	if c != nil {
		c.Set("openai_ws_transport_decision", string(wsDecision.Transport))
		c.Set("openai_ws_transport_reason", wsDecision.Reason)
	}
	ctx = withOpenAITransportRoute(ctx, "http", "native", wsDecision.Reason, "")
	if wsDecision.Transport == OpenAIUpstreamTransportResponsesWebsocketV2 {
		logOpenAIWSModeDebug(
			"selected account_id=%d account_type=%s transport=%s reason=%s model=%s stream=%v",
			account.ID,
			account.Type,
			normalizeOpenAIWSLogValue(string(wsDecision.Transport)),
			normalizeOpenAIWSLogValue(wsDecision.Reason),
			reqModel,
			reqStream,
		)
	}
	// 当前仅支持 WSv2；WSv1 命中时直接返回错误，避免出现“配置可开但行为不确定”。
	if wsDecision.Transport == OpenAIUpstreamTransportResponsesWebsocket {
		if c != nil {
			MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusBadRequest, gin.H{
				"error": gin.H{
					"type":    "invalid_request_error",
					"message": "OpenAI WSv1 is temporarily unsupported. Please enable responses_websockets_v2.",
				},
			})
		}
		return nil, errors.New("openai ws v1 is temporarily unsupported; use ws v2")
	}
	if passthroughEnabled {
		attemptImageIntentInvalidated := false
		if isCodexCLI && codexImageGenerationExplicitToolPolicy == codexImageGenerationExplicitToolPolicyStrip {
			strippedBody, changed, stripErr := stripOpenAIImageGenerationToolsFromRawPayload(body)
			if stripErr != nil {
				return nil, stripErr
			}
			if changed {
				body = strippedBody
				originalBody = strippedBody
				attemptImageIntentInvalidated = true
				logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Stripped /responses image_generation tool for Codex client by account policy")
			}
		}
		// 透传分支只需要轻量提取字段，避免热路径全量 Unmarshal。
		mappedModel := account.GetMappedModel(reqModel)
		reasoningEffort := extractOpenAIReasoningEffortFromView(requestView, mappedModel)
		// 国产模型默认 effort 补充：也要用 mappedModel 判定是否是 passback-required 上游。
		reasoningEffort = ApplyThinkingEnabledFallback(reasoningEffort, body, mappedModel)
		return s.forwardOpenAIPassthrough(
			ctx,
			c,
			account,
			originalBody,
			canonicalImageIntentBody,
			reqModel,
			attemptImageIntentInvalidated,
			reasoningEffort,
			reqStream,
			startTime,
		)
	}

	bodyModified := false
	clientPromptCacheKey := promptCacheKey
	var reqBody map[string]any
	ensureReqBody := func() (map[string]any, error) {
		if requestView.HasPatches() {
			patchedBody, patchErr := requestView.ApplyPatches()
			if patchErr != nil {
				return nil, patchErr
			}
			body = patchedBody
			requestView = newOpenAIRequestView(body)
			reqBody = nil
			bodyModified = false
		}
		if reqBody != nil {
			return reqBody, nil
		}
		decoded, decodeErr := requestView.Decode(c)
		if decodeErr != nil {
			return nil, rejectGatewayRequest(c, writeResponsesError, "Failed to parse request body", decodeErr)
		}
		reqBody = decoded
		return reqBody, nil
	}
	markPatchSet := func(path string, value any) {
		bodyModified = true
		if requestView.patchesDisabled {
			if reqBody != nil {
				setOpenAIRequestMapPath(reqBody, path, value)
			}
			return
		}
		requestView.MarkPatchSet(path, value)
	}
	markPatchDelete := func(path string) {
		bodyModified = true
		if requestView.patchesDisabled {
			if reqBody != nil {
				deleteOpenAIRequestMapPath(reqBody, path)
			}
			return
		}
		requestView.MarkPatchDelete(path)
	}
	disablePatch := func() {
		requestView.DisablePatches()
	}
	markDecodedModified := func() {
		bodyModified = true
		disablePatch()
	}

	apiKey := getAPIKeyFromContext(c)
	// Prefer the freshest revalidated image permission over the handshake Group
	// snapshot so a mid-wait relaxation or revocation is honored.
	imageGenerationAllowed := GroupAllowsImageGenerationLatest(c.Request.Context(), apiKeyGroup(apiKey))
	codexImageGenerationBridgeEnabled := isCodexCLI &&
		!isOpenAIResponsesLiteHeader(c.GetHeader(responsesLiteHeader)) &&
		imageGenerationAllowed &&
		codexImageGenerationExplicitToolPolicy != codexImageGenerationExplicitToolPolicyStrip &&
		s.isCodexImageGenerationBridgeEnabled(ctx, account, apiKey)
	var imageIntent bool
	canonicalImageIntent := resolveOpenAIImageIntentHint(c, reqModel, canonicalImageIntentBody, IsImageGenerationIntent)
	if isCodexCLI && codexImageGenerationExplicitToolPolicy == codexImageGenerationExplicitToolPolicyStrip {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if stripOpenAIImageGenerationTools(decoded) {
			markDecodedModified()
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Stripped /responses image_generation tool for Codex client by account policy")
		}
		imageIntent = IsImageGenerationIntentMap(openAIResponsesEndpoint, reqModel, decoded)
	} else {
		imageIntent = canonicalImageIntent
	}
	if imageIntent && !imageGenerationAllowed {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"type": "permission_error", "message": ImageGenerationPermissionMessage()}})
		return nil, errors.New("image generation disabled for group")
	}

	isCompactRequest := compactPath
	requestedModel := reqModel
	billingModel, upstreamModel := resolveOpenAIForwardMappedModels(account, requestedModel, isCompactRequest)
	if isCompactRequest {
		if compactModel := s.resolveOpenAICompactFallbackModel(account, requestedModel); compactModel != "" {
			upstreamModel = compactModel
		}
	}
	// Remember the decision across patch flushes and the subsequent OAuth transform.
	recovery := openAIAgentRecoveryFromContext(ctx)
	keepNativeMediaInput := requestView.InstructionsEmpty && account.UsesOpenAICodexProtocol() && openAIMediaRequirements(body)&(mediaClientVideo|mediaAudio) != 0
	synthesize := requestView.InstructionsEmpty && account.UsesOpenAICodexProtocol() && !compatMessagesBridge && !nativeCNResponses && !keepNativeMediaInput && (recovery == nil || !recovery.omittedHistory)
	cacheableDefault := synthesize && !isCompactRequest && usesCacheableCodexDeveloperPrefix(upstreamModel)
	if synthesize && !cacheableDefault {
		markPatchSet("instructions", defaultCodexSynthInstructions(upstreamModel))
	}
	if billingModel != requestedModel {
		logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Model mapping applied: %s -> %s (account: %s, isCodexCLI: %v)", requestedModel, billingModel, account.Name, isCodexCLI)
	}
	reqModel = billingModel
	if upstreamModel != requestedModel {
		markPatchSet("model", upstreamModel)
	}
	if upstreamModel != billingModel {
		if isCompactRequest {
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Compact model mapping applied: %s -> %s (account: %s, isCodexCLI: %v)", requestedModel, upstreamModel, account.Name, isCodexCLI)
		} else {
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Upstream model resolved: %s -> %s (account: %s, type: %s, isCodexCLI: %v)", billingModel, upstreamModel, account.Name, account.Type, isCodexCLI)
		}
	}
	if requestView.ReasoningEffort == "minimal" {
		markPatchSet("reasoning.effort", "none")
		logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Normalized reasoning.effort: minimal -> none (account: %s)", account.Name)
	}
	if cacheableDefault {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if applyCacheableCodexDefault(decoded, upstreamModel) {
			markDecodedModified()
		}
	}
	if requestView.TextFormatType == "json_schema" || requestView.ResponseFormatType == "json_schema" {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if normalizeOpenAIResponseFormatSchemas(decoded) {
			markDecodedModified()
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Normalized Responses JSON schema compatibility")
		}
	}

	imageIntent = imageIntent || IsImageGenerationIntent(openAIResponsesEndpoint, reqModel, nil) || isOpenAIImageGenerationModel(upstreamModel)
	if imageIntent && !imageGenerationAllowed {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"type": "permission_error", "message": ImageGenerationPermissionMessage()}})
		return nil, errors.New("image generation disabled for group")
	}

	// /responses/compact 是会话压缩请求：上游不接受 tool_choice（400 unknown_parameter），
	// 注入 image_generation 工具也没有意义，整块豁免。
	if imageGenerationAllowed && !isCompactRequest && (codexImageGenerationBridgeEnabled || isOpenAIImageGenerationModel(requestView.Model) || openAIRequestBodyImageGenerationToolNeedsNormalization(body) || isOpenAIImageGenerationModel(upstreamModel)) {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if codexImageGenerationBridgeEnabled && ensureOpenAIResponsesImageGenerationTool(decoded) {
			markDecodedModified()
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Injected /responses image_generation tool for Codex client")
		}
		if codexImageGenerationBridgeEnabled && ensureOpenAIResponsesImageGenerationToolChoiceAuto(decoded) {
			markDecodedModified()
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Set /responses image_generation tool_choice=auto for Codex client")
		}
		if normalizeOpenAIResponsesImageGenerationTools(decoded) {
			markDecodedModified()
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Normalized /responses image_generation tool payload")
		}
		if normalizeOpenAIResponsesImageOnlyModel(decoded) {
			markDecodedModified()
			if model, ok := decoded["model"].(string); ok {
				upstreamModel = strings.TrimSpace(model)
			}
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Normalized /responses image-only model request inbound_model=%s image_model=%s upstream_model=%s", requestView.Model, billingModel, upstreamModel)
		}
		if err := validateOpenAIResponsesImageModel(decoded, upstreamModel); err != nil {
			setOpsUpstreamError(c, http.StatusBadRequest, err.Error(), "")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": err.Error(), "param": "model"}})
			return nil, err
		}
		if hasOpenAIImageGenerationTool(decoded) {
			imageIntent = true
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] /responses image_generation request inbound_model=%s mapped_model=%s account_type=%s", requestView.Model, upstreamModel, account.Type)
		}
		if codexImageGenerationBridgeEnabled && applyCodexImageGenerationBridgeInstructions(decoded) {
			markDecodedModified()
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Added Codex image_generation bridge instructions")
		}
	} else if imageGenerationAllowed && imageIntent && openAIRequestBodyHasImageGenerationDeclaration(body) {
		// 完整 image_generation tool 只做 raw 计费读取，校验/桥接/旧字段迁移命中时才展开大 input map。
		logger.LegacyPrintf("service.openai_gateway", "[OpenAI] /responses image_generation request inbound_model=%s mapped_model=%s account_type=%s", requestView.Model, upstreamModel, account.Type)
	}

	if isCodexSparkModel(upstreamModel) && openAIRequestBodyMayContainImageInput(body) {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if err := validateCodexSparkInput(decoded, upstreamModel); err != nil {
			setOpsUpstreamError(c, http.StatusBadRequest, err.Error(), "")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": err.Error(), "param": "input"}})
			return nil, err
		}
	}

	// gpt-5.3-codex-spark also rejects the image_generation tool (HTTP 400,
	// param=tools). Strip it here so both APIKey and OAuth /responses paths are
	// covered regardless of the image-generation feature gate.
	if isCodexSparkModel(upstreamModel) && openAIRequestBodyHasImageGenerationDeclaration(body) {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if stripCodexSparkImageGenerationTools(decoded) {
			markDecodedModified()
		}
	}

	if account.UsesOpenAICodexProtocol() {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		readableReplay := false
		if recovery != nil && recovery.omittedHistory {
			if err := prepareOpenAI409OAuthReplay(ctx, c, decoded); err != nil {
				return nil, err
			}
			readableReplay = true
			markDecodedModified()
		}
		// Responses OAuth 与 Chat 兼容入口保持一致：纯文本 system 可以无损提升后删除，
		// JSON object 模式仍需在 input 中保留 JSON 指令供上游兼容校验。
		omitPromotedSystemMessages := !readableReplay && !strings.EqualFold(
			requestView.TextFormatType,
			"json_object",
		)
		options := codexOAuthTransformOptions{
			IsCodexCLI:                          isCodexCLI,
			IsCompact:                           isCompactRequest,
			SkipDefaultInstructions:             compatMessagesBridge || readableReplay || cacheableDefault || keepNativeMediaInput,
			PreserveToolCallIDs:                 compatMessagesBridge,
			OmitPromotedSystemMessagesFromInput: omitPromotedSystemMessages,
			ResponsesLite:                       responsesLite,
		}
		recovery.configureCodexHistory(&options, GetOpenAIClientTransport(c) != OpenAIClientTransportWS)
		codexResult := applyCodexOAuthTransformWithOptions(decoded, options)
		if compatMessagesBridge || keepNativeMediaInput {
			ensureCodexOAuthInstructionsField(decoded)
			markDecodedModified()
		}
		if codexResult.Error != nil {
			if codexResult.Error == errCodexHistoryInputChanged {
				return nil, openAIAgentRecoveryRefusal(ctx, "input_integrity")
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": codexResult.Error.Error()}})
			return nil, codexResult.Error
		}
		if readableReplay {
			mergeCodexToolNameReverse(c, codexResult.ToolNameReverse)
		} else {
			setCodexToolNameReverse(c, codexResult.ToolNameReverse)
		}
		if codexResult.Modified {
			markDecodedModified()
		}
		harvestPins := s.harvestPinsCodexIdentity(ctx, account, upstreamModel)
		// 带真实 device_id 时补齐 client_metadata 安装标识，与真实 Codex 对齐（compact 形态不同，跳过）。
		// Harvest-bound traffic must keep the issuing probe's empty metadata;
		// injecting openai_device_id here is a second installation identity.
		if !isCompactRequest && !harvestPins && applyCodexClientMetadata(decoded, account) {
			markDecodedModified()
		}
		// Stage the fallback before credential scoping so the body and HTTP
		// session headers use the same seed as an explicit client cache key.
		if _, provided := decoded["prompt_cache_key"]; !provided && !compatMessagesBridge && account.IsOpenAIOAuth() {
			if key := responsesHeaderPromptCacheKey(c, apiKeyID); key != "" {
				decoded["prompt_cache_key"] = key
				markDecodedModified()
			}
		}
		if currentClientPromptCacheKey, ok := decoded["prompt_cache_key"].(string); ok {
			clientPromptCacheKey = currentClientPromptCacheKey
		}
		// Account namespace is orthogonal to fingerprint convergence: preserve
		// each client's identity cardinality, but never reuse it across OAuth
		// credentials after scheduler failover.
		if !isCompactRequest && !harvestPins && applyCodexAccountIdentityClientMetadataMap(decoded, codexAccountIdentitySource(c, account), getAPIKeyIDFromContext(c), codexClientSessionID(c)) {
			markDecodedModified()
		}
		stageCodexFingerprintIDs(c, nil)
		// 指纹收敛：一次性解析收敛 ID，请求体和出站头共享同一份 IDs（保证 turn_id 等随机字段一致）。
		// fingerprintIDs 在此处解析，后续 buildUpstreamRequest 中使用同一份。
		if !isCompactRequest && !harvestPins {
			var clientHeaders http.Header
			if c != nil && c.Request != nil {
				clientHeaders = c.Request.Header
			}
			fpIDs := resolveCodexFingerprintIDsFromRequest(account, clientHeaders)
			if fpIDs != nil {
				if applyCodexFingerprintClientMetadata(decoded, fpIDs) {
					markDecodedModified()
				}
			}
			// 将 fpIDs 存入 gin context，供 buildUpstreamRequest 中头改写使用。
			// 无条件覆写（含 nil）：failover 从收敛账号切到 off 账号时，上一
			// 账号的 IDs 不得残留（stageCodexFingerprintIDs 注释）。
			stageCodexFingerprintIDs(c, fpIDs)
		}
		if codexResult.NormalizedModel != "" {
			upstreamModel = codexResult.NormalizedModel
		}
		if s.pinHarvestIdentityMapsForModel(ctx, account, upstreamModel, decoded) {
			markDecodedModified()
		}
		if strings.TrimSpace(clientPromptCacheKey) != "" {
			// The body now carries an account-scoped value. Keep the original here
			// so the header builder derives the same namespace exactly once.
			promptCacheKey = clientPromptCacheKey
		} else if currentPromptCacheKey, ok := decoded["prompt_cache_key"].(string); ok && currentPromptCacheKey != "" {
			// Fingerprint convergence may inject a default key when the client did
			// not provide one; preserve that existing fallback.
			promptCacheKey = currentPromptCacheKey
		} else if codexResult.PromptCacheKey != "" {
			promptCacheKey = codexResult.PromptCacheKey
		}
		if session := s.harvestPinnedSessionForModel(ctx, account, upstreamModel); session != "" {
			promptCacheKey = session
		}
	}

	if !SupportsVerbosity(upstreamModel) && requestView.HasTextVerbosity {
		markPatchDelete("text.verbosity")
	}

	if !isCodexCLI {
		maxOutputTokens := requestView.MaxOutputTokens
		hasEffectiveMaxOutputTokens := maxOutputTokens.Exists() && maxOutputTokens.Type != gjson.Null
		if maxOutputTokens.Exists() {
			switch account.Platform {
			case PlatformOpenAI, PlatformDeepseek, PlatformQwen, PlatformOllamaCloud:
				// Preserve Responses-native output limits unless the selected upstream
				// explicitly rejects the field in the bounded HTTP retry loop below.
				// Ollama Cloud over-cap values are clamped after this switch.
			case PlatformAnthropic:
				decoded, decodeErr := ensureReqBody()
				if decodeErr != nil {
					return nil, decodeErr
				}
				delete(decoded, "max_output_tokens")
				if _, hasMaxTokens := decoded["max_tokens"]; hasEffectiveMaxOutputTokens && !hasMaxTokens {
					decoded["max_tokens"] = maxOutputTokens.Value()
				}
				markDecodedModified()
			case PlatformGemini:
				markPatchDelete("max_output_tokens")
			default:
				if !account.UsesOpenAICodexProtocol() {
					markPatchDelete("max_output_tokens")
				}
			}
		}
		// /v1/responses 的规范输出上限字段是 max_output_tokens；部分客户端仍按
		// Chat Completions 习惯发送 max_tokens，兼容 Responses 上游会拒绝该字段（#4417）。
		// 仅对 OpenAI 平台归一化：Anthropic 合法使用 max_tokens，其 max_output_tokens
		// 反向转换已在上方 switch 中处理。
		if account.Platform == PlatformOpenAI {
			if maxTokens := requestView.MaxTokens; maxTokens.Exists() {
				if !hasEffectiveMaxOutputTokens && !isCompactRequest && maxTokens.Type != gjson.Null {
					markPatchSet("max_output_tokens", maxTokens.Value())
				}
				markPatchDelete("max_tokens")
			}
		}
		if requestView.HasMaxCompletionTokens && (account.Type == AccountTypeAPIKey || account.Platform != PlatformOpenAI) {
			markPatchDelete("max_completion_tokens")
		}
		if requestView.HasPromptCacheRetention {
			markPatchDelete("prompt_cache_retention")
		}
		if requestView.HasSafetyIdentifier {
			markPatchDelete("safety_identifier")
		}
		if requestView.HasPromptCacheOptions {
			markPatchDelete("prompt_cache_options")
		}
	}
	// Ollama Cloud（实际 Responses 上游为 ollama.com）输出上限 clamp：对 Codex 与
	// 非 Codex 客户端一律执行（真实 Codex 客户端同样会带超限 max_output_tokens 被
	// ollama.com 以 400 拒绝）。在 `!isCodexCLI` 归一化块之后独立调用：非 Codex 时
	// 位于平台字段归一化之后，不跳过原有平台 switch（patch 按追加顺序应用，set 在
	// 先前的 delete/set 之后生效）；Codex 请求不做归一化，直接按 body 现值判定。
	// 生效值来自 max_tokens（无 max_output_tokens 的非 openai 平台）时，
	// markPatchDelete("max_tokens") 与第 601 行一样按追加顺序在 set 之后应用。
	if clampedCap, ok, sourceField := ollamaCloudResponsesMaxOutputTokensClamp(account, upstreamModel, body); ok {
		markPatchSet("max_output_tokens", clampedCap)
		if sourceField == "max_tokens" {
			markPatchDelete("max_tokens")
		}
	}
	if wsDecision.Transport != OpenAIUpstreamTransportResponsesWebsocketV2 &&
		!account.IsOpenAIApiKey() && !account.QwenSessionCacheEnabled() && requestView.HasPreviousResponseID {
		markPatchDelete("previous_response_id")
	}
	if openAIRequestBodyMayContainEmptyBase64InputImage(body) {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if sanitizeEmptyBase64InputImagesInOpenAIRequestBodyMap(decoded) {
			markDecodedModified()
		}
	}

	rawTier := requestView.ServiceTier
	if forcedTier := openAIGroupForcedServiceTier(ctx, account, upstreamModel); forcedTier != "" {
		rawTier = forcedTier
		if requestView.ServiceTier != forcedTier {
			markPatchSet("service_tier", forcedTier)
		}
	}
	if rawTier != "" {
		if normTier := normalizedOpenAIServiceTierValue(rawTier); normTier != "" {
			action, errMsg := s.evaluateOpenAIFastPolicy(ctx, account, upstreamModel, normTier)
			switch action {
			case BetaPolicyActionBlock:
				msg := errMsg
				if msg == "" {
					msg = fmt.Sprintf("openai service_tier=%s is not allowed for model %s", normTier, upstreamModel)
				}
				blocked := &OpenAIFastBlockedError{Message: msg}
				writeOpenAIFastPolicyBlockedResponse(c, blocked)
				return nil, blocked
			case BetaPolicyActionFilter:
				markPatchDelete("service_tier")
			case OpenAIFastPolicyActionForcePriority:
				if rawTier != OpenAIFastTierPriority {
					markPatchSet("service_tier", OpenAIFastTierPriority)
				}
			default:
				if normTier != rawTier {
					markPatchSet("service_tier", normTier)
				}
			}
		}
	} else if s.shouldForceOpenAIFastPriorityForMissingTier(ctx, account, upstreamModel) {
		markPatchSet("service_tier", OpenAIFastTierPriority)
	}

	if account.UsesOpenAICodexProtocol() {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if input, ok := decoded["input"].([]any); ok && sanitizeOpenAIResponsesOrphanToolOutputs(
			decoded,
			input,
			strings.TrimSpace(firstNonEmptyString(decoded["previous_response_id"])) != "",
		) {
			markDecodedModified()
		}
	}
	if reqBody != nil || openAIResponsesInputMayNeedTruncation(body) {
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return nil, decodeErr
		}
		if truncateOpenAIResponsesInputText(decoded) {
			markDecodedModified()
		}
	}

	if bodyModified {
		if requestView.HasPatches() {
			if patchedBody, patchErr := requestView.ApplyPatches(); patchErr == nil {
				body = patchedBody
				requestView = newOpenAIRequestView(body)
				reqBody = nil
				bodyModified = false
			}
		}
		if bodyModified {
			decoded, decodeErr := ensureReqBody()
			if decodeErr != nil {
				return nil, decodeErr
			}
			var marshalErr error
			body, marshalErr = marshalOpenAIForwardBody(decoded, len(body))
			if marshalErr != nil {
				return nil, fmt.Errorf("serialize request body: %w", marshalErr)
			}
			requestView = newOpenAIRequestView(body)
		}
	}
	if cappedBody, changed, policyErr := enforceOpenAIGPT63PersistentCeilingFromContext(ctx, account, upstreamModel, body); policyErr != nil {
		if IsReasoningEffortPolicyDenied(policyErr) {
			writeOpenAIReasoningEffortPolicyDeniedResponse(c, policyErr)
		}
		return nil, policyErr
	} else if changed {
		body = cappedBody
		requestView = newOpenAIRequestView(body)
		reqBody = nil
	}
	// Run after orphan-output filtering and all request-map rebuilds so a
	// compaction trigger cannot remain ahead of surviving history items.
	if normalizedBody, changed, normalizeErr := normalizeCompactionTriggerInputOrderValidated(body, bodyValidated); normalizeErr != nil {
		return nil, fmt.Errorf("normalize compaction trigger order: %w", normalizeErr)
	} else if changed {
		body = normalizedBody
		requestView = newOpenAIRequestView(body)
		reqBody = nil
	}
	// 剥离本会话或同 API Key 在目标账号上已被上游判定失效的加密项（invalid_encrypted_content lineage），
	// 阻断同一失效密文随客户端历史在每一轮重复触发"被拒→剥离→重试/重连"。
	// 会话键优先沿用客户端原始身份派生的执行作用域（与 WS 接入路径一致），
	// 避免账号 namespace/指纹改写或重试体改写导致键漂移。
	lineageGroupID := getOpenAIGroupIDFromContext(c)
	lineageEntryBody := body
	lineageSessionHash := ""
	if stateStore := s.getOpenAIWSStateStore(); !s.openAILegacyCompatibility() && !openAIAgentRecoveryPreservesHistory(ctx) && stateStore != nil && stateStore.HasAnySessionInvalidEncryptedContent() {
		sessionHash := s.openAIWSLineageSessionHashFromContext(c, body)
		lineageSessionHash = openAIEncryptedLineageKey(c, account.ID, sessionHash)
		if invalidDigests := s.invalidEncryptedContentDigestsForAccount(lineageGroupID, sessionHash, apiKeyID, account.ID); len(invalidDigests) > 0 {
			strippedBody, strippedCount := s.stripSessionInvalidEncryptedContentLogged(
				body, invalidDigests, preserveReasoningID, "invalid_encrypted_lineage_strip", account.ID, 0,
			)
			if strippedCount > 0 {
				body = strippedBody
				lineageEntryBody = body
				requestView = newOpenAIRequestView(body)
				reqBody = nil
			}
		}
	}
	// 上游通过 WS/SSE 拒绝密文时，安全的一次恢复及无法恢复的出口都记录
	// 可明确归属的进场密文摘要，供后续 turn 使用同一 lineage 会话键。
	markInvalidEncryptedContentLineage := func(transport string, rejectedBody, rejection []byte) {
		if isControlledExperiment(ctx) || openAIAgentRecoveryPreservesHistory(ctx) {
			return
		}
		invalidDigests := openAIRejectedEncryptedDigests(rejectedBody, rejection)
		if len(invalidDigests) == 0 {
			return
		}
		if lineageSessionHash == "" {
			lineageSessionHash = openAIEncryptedLineageKey(c, account.ID, s.openAIWSLineageSessionHashFromContext(c, lineageEntryBody))
		}
		s.markOpenAIWSInvalidEncryptedContentLineage(lineageGroupID, lineageSessionHash, invalidDigests)
		logOpenAIWSModeInfo(
			"invalid_encrypted_content_lineage_mark account_id=%d transport=%s digests=%d",
			account.ID,
			transport,
			len(invalidDigests),
		)
	}
	imageBillingModel := ""
	imageSizeTier := ""
	imageInputSize := ""
	if imageIntent {
		var imageCfg OpenAIResponsesImageBillingConfig
		var imageCfgErr error
		if reqBody != nil {
			imageCfg, imageCfgErr = resolveOpenAIResponsesImageBillingConfigDetailed(reqBody, billingModel)
		} else {
			imageCfg, imageCfgErr = resolveOpenAIResponsesImageBillingConfigDetailedFromBody(body, billingModel)
		}
		if imageCfgErr != nil {
			setOpsUpstreamError(c, http.StatusBadRequest, imageCfgErr.Error(), "")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": imageCfgErr.Error(), "param": "size"}})
			return nil, imageCfgErr
		}
		imageBillingModel = imageCfg.Model
		imageSizeTier = imageCfg.SizeTier
		imageInputSize = imageCfg.InputSize
	}
	// Get access token. Non-WS attempts re-read the authoritative account and
	// refresh this token immediately before building the request below.
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	SetOpsUpstreamModel(c, upstreamModel)

	// Native WS keeps its retry policy. HTTP SSE acceleration may fall back
	// only after a local pre-send rejection or an eligible handshake failure.
	if wsDecision.Transport == OpenAIUpstreamTransportResponsesWebsocketV2 {
		// WS 分支需要结构化 payload 与重连恢复，命中后再触发 full-map decode。
		wsReqBody, err := ensureReqBody()
		if err != nil {
			return nil, err
		}
		_, hasPreviousResponseID := wsReqBody["previous_response_id"]
		logOpenAIWSModeDebug(
			"forward_start account_id=%d account_type=%s model=%s stream=%v has_previous_response_id=%v",
			account.ID,
			account.Type,
			upstreamModel,
			reqStream,
			hasPreviousResponseID,
		)
		maxAttempts := openAIWSReconnectRetryLimit + 1
		if isControlledExperiment(ctx) {
			maxAttempts = 1
		}
		wsAttempts := 0
		var wsResult *OpenAIForwardResult
		var wsErr error
		wsLastFailureReason := ""
		agentTaskRecoveryTried := false
		wsPrevResponseRecoveryTried := false
		wsInvalidEncryptedContentRecoveryTried := false
		recoverPrevResponseNotFound := func(attempt int) bool {
			if wsPrevResponseRecoveryTried {
				return false
			}
			previousResponseID := openAIWSPayloadString(wsReqBody, "previous_response_id")
			if previousResponseID == "" {
				logOpenAIWSModeInfo(
					"reconnect_prev_response_recovery_skip account_id=%d attempt=%d reason=missing_previous_response_id previous_response_id_present=false",
					account.ID,
					attempt,
				)
				return false
			}
			if HasFunctionCallOutput(wsReqBody) {
				logOpenAIWSModeInfo(
					"reconnect_prev_response_recovery_skip account_id=%d attempt=%d reason=has_function_call_output previous_response_id_present=true",
					account.ID,
					attempt,
				)
				return false
			}
			delete(wsReqBody, "previous_response_id")
			wsPrevResponseRecoveryTried = true
			logOpenAIWSModeInfo(
				"reconnect_prev_response_recovery account_id=%d attempt=%d action=drop_previous_response_id retry=1 previous_response_id=%s previous_response_id_kind=%s",
				account.ID,
				attempt,
				truncateOpenAIWSLogValue(previousResponseID, openAIWSIDValueMaxLen),
				normalizeOpenAIWSLogValue(ClassifyOpenAIPreviousResponseIDKind(previousResponseID)),
			)
			return true
		}
		recoverInvalidEncryptedContent := func(attempt int, rejection []byte) bool {
			rejectedBody := openAIEncryptedAttemptBody(wsReqBody)
			if s.openAILegacyCompatibility() || wsInvalidEncryptedContentRecoveryTried || isControlledExperiment(ctx) || ctx.Err() != nil {
				return false
			}
			// Attribute only the rejected item from this attempt; later failures
			// cannot poison unrelated ciphertexts from the original input.
			invalidDigests := openAIRejectedEncryptedDigests(rejectedBody, rejection)
			removedReasoningItems := stripOpenAIInvalidEncryptedContentItems(wsReqBody, openAIEncryptedDigestSet(invalidDigests), preserveReasoningID) > 0
			wsInvalidEncryptedContentRecoveryTried = true
			if !removedReasoningItems {
				logOpenAIWSModeInfo(
					"reconnect_invalid_encrypted_content_recovery_skip account_id=%d attempt=%d reason=missing_encrypted_reasoning_items",
					account.ID,
					attempt,
				)
				return false
			}
			if len(invalidDigests) > 0 {
				if lineageSessionHash == "" {
					lineageSessionHash = openAIEncryptedLineageKey(c, account.ID, s.openAIWSLineageSessionHashFromContext(c, lineageEntryBody))
				}
			}
			previousResponseID := openAIWSPayloadString(wsReqBody, "previous_response_id")
			hasFunctionCallOutput := HasFunctionCallOutput(wsReqBody)
			if previousResponseID != "" && !hasFunctionCallOutput {
				delete(wsReqBody, "previous_response_id")
			}
			logOpenAIWSModeInfo(
				"reconnect_invalid_encrypted_content_recovery account_id=%d attempt=%d action=drop_encrypted_reasoning_items retry=1 targeted=%v previous_response_id_present=%v previous_response_id=%s previous_response_id_kind=%s has_function_call_output=%v dropped_previous_response_id=%v",
				account.ID,
				attempt,
				len(invalidDigests) > 0,
				previousResponseID != "",
				truncateOpenAIWSLogValue(previousResponseID, openAIWSIDValueMaxLen),
				normalizeOpenAIWSLogValue(ClassifyOpenAIPreviousResponseIDKind(previousResponseID)),
				hasFunctionCallOutput,
				previousResponseID != "" && !hasFunctionCallOutput,
			)
			return true
		}
		retryBudget := s.openAIWSRetryTotalBudget()
		retryStartedAt := time.Now()
	wsRetryLoop:
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			wsAttempts = attempt
			c.Set(openAIStreamEncryptedRejectionContextKey, []byte(nil))
			_ = takeOpenAIStreamInvalidEncryptedContent(c)
			wsResult, wsErr = s.forwardOpenAIWSV2(
				ctx,
				c,
				account,
				wsReqBody,
				clientPromptCacheKey,
				wsExecutionScope,
				token,
				wsDecision,
				isCodexCLI,
				reqStream,
				originalModel,
				upstreamModel,
				startTime,
				attempt,
				wsLastFailureReason,
				&agentTaskRecoveryTried,
			)
			if wsErr == nil {
				break
			}
			var capacityFailover *UpstreamFailoverError
			if errors.As(wsErr, &capacityFailover) && !c.Writer.Written() {
				if capacityFailover.Reason != OpenAIWSSSEQuotaRejectedReason {
					return nil, wsErr
				}
				if wsResult != nil {
					wsResult.UpstreamModel = upstreamModel
					wsResult.BillingModel = billingModel
				}
				return wsResult, wsErr
			}
			if IsOpenAITurnAdmissionError(wsErr) {
				return nil, wsErr
			}
			streamRejectedEncryptedContent := takeOpenAIStreamInvalidEncryptedContent(c)
			if (c != nil && c.Writer != nil && c.Writer.Written()) || accelerateHTTPSSE {
				// 下方的剥离重试在这里不可达，只补记 lineage 供下一轮进场预剥离。
				if streamRejectedEncryptedContent && codexWSAnchorFromContext(ctx) == nil {
					markInvalidEncryptedContentLineage("ws", openAIEncryptedAttemptBody(wsReqBody), openAIStreamEncryptedRejection(c))
				}
				break
			}
			var taskRecoveredErr *agentIdentityTaskRecoveredError
			if errors.As(wsErr, &taskRecoveredErr) {
				continue
			}

			reason, retryable := classifyOpenAIWSReconnectReason(wsErr)
			if reason != "" {
				wsLastFailureReason = reason
			}
			// previous_response_not_found 说明续链锚点不可用：
			// 对非 function_call_output 场景，允许一次“去掉 previous_response_id 后重放”。
			if codexWSAnchorFromContext(ctx) == nil && reason == "previous_response_not_found" && recoverPrevResponseNotFound(attempt) {
				continue
			}
			if codexWSAnchorFromContext(ctx) == nil && reason == "invalid_encrypted_content" && recoverInvalidEncryptedContent(attempt, openAIStreamEncryptedRejection(c)) {
				continue
			}
			if codexWSAnchorFromContext(ctx) != nil {
				break
			}
			if retryable && attempt < maxAttempts {
				backoff := s.openAIWSRetryBackoff(attempt)
				if retryBudget > 0 && time.Since(retryStartedAt)+backoff > retryBudget {
					s.recordOpenAIWSRetryExhausted()
					logOpenAIWSModeInfo(
						"reconnect_budget_exhausted account_id=%d attempts=%d max_retries=%d reason=%s elapsed_ms=%d budget_ms=%d",
						account.ID,
						attempt,
						openAIWSReconnectRetryLimit,
						normalizeOpenAIWSLogValue(reason),
						time.Since(retryStartedAt).Milliseconds(),
						retryBudget.Milliseconds(),
					)
					break
				}
				s.recordOpenAIWSRetryAttempt(backoff)
				logOpenAIWSModeInfo(
					"reconnect_retry account_id=%d retry=%d max_retries=%d reason=%s backoff_ms=%d",
					account.ID,
					attempt,
					openAIWSReconnectRetryLimit,
					normalizeOpenAIWSLogValue(reason),
					backoff.Milliseconds(),
				)
				if backoff > 0 {
					timer := time.NewTimer(backoff)
					select {
					case <-ctx.Done():
						if !timer.Stop() {
							<-timer.C
						}
						wsErr = wrapOpenAIWSFallback("retry_backoff_canceled", ctx.Err())
						break wsRetryLoop
					case <-timer.C:
					}
				}
				continue
			}
			if retryable {
				s.recordOpenAIWSRetryExhausted()
				logOpenAIWSModeInfo(
					"reconnect_exhausted account_id=%d attempts=%d max_retries=%d reason=%s",
					account.ID,
					attempt,
					openAIWSReconnectRetryLimit,
					normalizeOpenAIWSLogValue(reason),
				)
			} else if reason != "" {
				s.recordOpenAIWSNonRetryableFastFallback()
				logOpenAIWSModeInfo(
					"reconnect_stop account_id=%d attempt=%d reason=%s",
					account.ID,
					attempt,
					normalizeOpenAIWSLogValue(reason),
				)
			}
			break
		}
		if wsErr == nil {
			firstTokenMs := int64(0)
			hasFirstTokenMs := wsResult != nil && wsResult.FirstTokenMs != nil
			if hasFirstTokenMs {
				firstTokenMs = int64(*wsResult.FirstTokenMs)
			}
			requestID := ""
			if wsResult != nil {
				requestID = strings.TrimSpace(wsResult.RequestID)
			}
			logOpenAIWSModeDebug(
				"forward_succeeded account_id=%d request_id=%s stream=%v has_first_token_ms=%v first_token_ms=%d ws_attempts=%d",
				account.ID,
				requestID,
				reqStream,
				hasFirstTokenMs,
				firstTokenMs,
				wsAttempts,
			)
			wsResult.UpstreamModel = upstreamModel
			if wsResult.BillingModel == "" {
				wsResult.BillingModel = billingModel
			}
			if wsResult.ImageCount > 0 {
				wsResult.ImageSize = imageSizeTier
				wsResult.ImageInputSize = imageInputSize
				wsResult.BillingModel = imageBillingModel
			}
			return wsResult, nil
		}
		if IsOpenAIRPMError(wsErr) {
			return nil, wsErr
		}
		fallbackReason := ""
		if accelerateHTTPSSE && !isControlledExperiment(ctx) {
			fallbackReason = openAIWSSSEFallbackReason(ctx, c, wsErr)
		}
		if fallbackReason == "" {
			s.writeOpenAIWSFallbackErrorResponse(c, account, wsErr)
			if accelerateHTTPSSE && wsResult != nil {
				wsResult.UpstreamModel = upstreamModel
				if wsResult.BillingModel == "" {
					wsResult.BillingModel = billingModel
				}
				if wsResult.ImageCount > 0 {
					wsResult.ImageSize = imageSizeTier
					wsResult.ImageInputSize = imageInputSize
					wsResult.BillingModel = imageBillingModel
				}
			}
			if accelerateHTTPSSE {
				return wsResult, wsErr
			}
			return nil, wsErr
		}
		// Discard the unused WS handshake header before HTTP commits its own.
		c.Writer.Header().Del(openAIWSTurnStateHeader)
		// WS skipped the HTTP namespace policy above. A local pre-send or
		// handshake fallback must honor the same request/response mapping as
		// ordinary HTTP, not just change the transport metadata.
		body, err = normalizeOpenAIResponsesNamespaces(c, account, body, OpenAIUpstreamTransportHTTPSSE, passthroughEnabled, compactPath)
		if err != nil {
			return nil, err
		}
		if !account.IsOpenAIApiKey() {
			body, _, err = dropPreviousResponseIDFromRawPayload(body)
			if err != nil {
				return nil, err
			}
		}
		requestView = newOpenAIRequestView(body)
		reqBody = nil
		c.Set("openai_ws_transport_decision", string(OpenAIUpstreamTransportHTTPSSE))
		c.Set("openai_ws_transport_reason", fallbackReason)
		ctx = withOpenAITransportRoute(ctx, "http", "native", fallbackReason, fallbackReason)
	}

	reasoningEffort := extractOpenAIReasoningEffortFromView(requestView, upstreamModel, billingModel, originalModel)
	// 国产模型默认 effort 补充：此处 reqModel 已被 mapping 重写为 billingModel。
	reasoningEffort = ApplyThinkingEnabledFallback(reasoningEffort, body, reqModel)
	reasoningEffortValue := ""
	if reasoningEffort != nil {
		reasoningEffortValue = *reasoningEffort
	}
	firstOutputTimeout := time.Duration(0)
	if reqStream && account.Platform == PlatformOpenAI {
		firstOutputTimeout = s.openAIFirstOutputTimeout(reasoningEffortValue)
	}

	// An alternate gateway gets exactly one HTTP attempt, including internal retries.
	filteredRetry, filteredEnabled := ctx.Value(requestFilteredKey{}).(bool)
	var filteredHost string
	if filteredEnabled {
		filteredHost = s.OpenAIRequestFilteredHost(account)
	}
	httpInvalidEncryptedContentRetryTried := filteredRetry
	nativeHTTPAttempts := 0
	accountBoundHistoryRetryTried := filteredRetry
	compactModelFallbackRetried := filteredRetry
	agentTaskRecoveryTried := filteredRetry
	// #8933: the whole request gets at most one extra attempt after an upstream
	// connection reset that happened before any byte reached the client. The
	// retry stays on the same account and is invisible to failover accounting.
	connectionResetRetryUsed := filteredRetry
	effortAttempt, preparedBody := s.prepareEffortFallback(ctx, account, body)
	if !bytes.Equal(body, preparedBody) {
		body = preparedBody
		requestView, reqBody = newOpenAIRequestView(body), nil
	}
	rejectedFieldRetryState := openAIResponsesRejectedFieldRetryStateForRequest(c, body)
	// HTTP 400 and pre-output SSE rejection share one same-account retry.
	recoverInvalidEncryptedContentHTTP := func(resp *http.Response, rejection []byte) (bool, error) {
		if s.openAILegacyCompatibility() || isControlledExperiment(ctx) || openAIAgentRecoveryPreservesHistory(ctx) || httpInvalidEncryptedContentRetryTried || ctx.Err() != nil ||
			(c != nil && c.Request != nil && c.Request.Context().Err() != nil) || openAIStreamClientOutputStarted(c, false) {
			return false, nil
		}
		decoded, decodeErr := ensureReqBody()
		if decodeErr != nil {
			return false, decodeErr
		}
		if stripOpenAIInvalidEncryptedContentItems(decoded, openAIEncryptedDigestSet(openAIRejectedEncryptedDigests(body, rejection)), preserveReasoningID) == 0 {
			return false, nil
		}
		retryBody, marshalErr := marshalOpenAIForwardBody(decoded, len(body))
		if marshalErr != nil {
			return false, fmt.Errorf("serialize invalid_encrypted_content retry body: %w", marshalErr)
		}
		body = retryBody
		requestView = newOpenAIRequestView(body)
		reqBody = nil
		httpInvalidEncryptedContentRetryTried = true
		rejectedFieldRetryState.remember(body)
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
			Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
			UpstreamStatusCode: resp.StatusCode, UpstreamRequestID: resp.Header.Get("x-request-id"),
			Kind: "retry", Reason: "invalid_encrypted_content",
			Message: "Upstream rejected encrypted reasoning; retrying once on the same account",
		})
		resetNativeSearchAttempt(c, account)
		logger.LegacyPrintf("service.openai_gateway", "invalid_encrypted_content_same_account_retry account_id=%d", account.ID)
		return true, nil
	}
	for {
		APIKeyGroupFailoverFromContext(ctx).beginUpstreamAttempt()
		latest, admissionErr := s.admitOpenAITurn(ctx, c, account, extractOpenAICodexTicketModel(body), body)
		if admissionErr != nil {
			return nil, admissionErr
		}
		account = latest
		token, _, err = s.GetAccessToken(ctx, account)
		if err != nil {
			return nil, err
		}

		// Build upstream request
		upstreamCtx, releaseUpstreamCtx := detachUpstreamContext(ctx)
		var headerGuard *openAIFirstOutputHeaderGuard
		if firstOutputTimeout > 0 {
			upstreamCtx, headerGuard = newOpenAIFirstOutputHeaderGuard(
				upstreamCtx, releaseUpstreamCtx, startTime.Add(firstOutputTimeout),
			)
		}
		upstreamReq, err := s.buildUpstreamRequest(upstreamCtx, c, account, body, token, reqStream, promptCacheKey, isCodexCLI)
		if headerGuard == nil {
			releaseUpstreamCtx()
		}
		if err != nil {
			if headerGuard != nil {
				headerGuard.close()
			}
			return nil, err
		}

		// The native API-key path sends body unchanged after per-account
		// normalization. Never replay tools, including implicit image bridges.
		unsafeReplay := filteredRetry && (filteredHost == "" || imageIntent || !OpenAIRequestFilteredReplaySafe(c, body))
		wrongDestination := filteredHost != "" && (upstreamReq.URL.Scheme != "https" ||
			!strings.EqualFold(strings.TrimSuffix(upstreamReq.URL.Hostname(), "."), filteredHost))
		if unsafeReplay || wrongDestination {
			if headerGuard != nil {
				headerGuard.close()
			}
			_ = upstreamReq.Body.Close()
			failure := requestFilteredFailure()
			failure.NextAccountAction = NextAccountStop
			return nil, failure
		}
		if filteredHost != "" {
			upstreamReq = upstreamReq.WithContext(WithHTTPUpstreamRedirectsDisabled(upstreamReq.Context()))
			if filteredRetry {
				// Recovered-error events auto-enrich with client identifiers.
				// Emit only fixed fields through the Ops system log instead.
				logger.WriteSinkEvent("info", requestFilteredAuditComponent, "alternate_attempt", nil)
			}
		}

		// Get proxy URL
		proxyURL := ""
		if account.ProxyID != nil && account.Proxy != nil {
			proxyURL = account.Proxy.URL()
		}

		// Send request
		if err := s.applyOpenAICodexTicket(ctx, account, extractOpenAICodexTicketModel(body), upstreamReq.Header); err != nil {
			if headerGuard != nil {
				headerGuard.close()
			}
			return nil, err
		}
		completeAgentRecovery, recoveryErr := s.prepareOpenAIAgentRecoveryAttempt(ctx, account, upstreamReq)
		if recoveryErr != nil {
			if headerGuard != nil {
				headerGuard.close()
			}
			return nil, recoveryErr
		}
		defer completeAgentRecovery(false) // revoke pending exposure on every early return
		upstreamStart := time.Now()
		// Snapshot the client-visible byte count before the attempt so the reset
		// retry below can prove this attempt wrote nothing (keepalive comments are
		// excluded, matching the first-output failover accounting).
		attemptOutputSizeBefore := OpenAICompactKeepaliveAdjustedWrittenSize(c)
		resp, err := func() (*http.Response, error) {
			stop := s.startOpenAIHeaderWaitKeepalive(c, reqStream)
			defer stop()
			nativeHTTPAttempts++
			return s.doOpenAIUpstream(upstreamReq, proxyURL, account)
		}()
		SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(upstreamStart).Milliseconds())
		var phaseTimeout *openAIHTTPPhaseTimeout
		if errors.As(err, &phaseTimeout) {
			if headerGuard != nil {
				headerGuard.close()
			}
			return nil, handleOpenAIHTTPPhaseError(c, account, err)
		}

		if errors.Is(err, ErrCodexTicketResponseRejected) {
			if headerGuard != nil {
				headerGuard.close()
			}
			return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, err, false)
		}
		if headerGuard != nil && headerGuard.stopHeaderWait() {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			headerGuard.close()
			return nil, s.newOpenAIFirstOutputTimeoutError(
				ctx, c, account, opsUpstreamProxyID(account), opsUpstreamProxyName(account),
				startTime, originalModel, reasoningEffortValue,
				firstOutputTimeout, "response_headers", nil,
			)
		}
		if err != nil {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if headerGuard != nil {
				headerGuard.close()
			}
			// A peer reset can arrive after the upstream consumed the POST but
			// before response headers. Preserve its terminal transport-error path
			// before considering the generic pre-output connection-reset retry.
			if resetErr, handled := handleOpenAIHTTP2PeerReset(c, account, "", err); handled {
				return nil, resetErr
			}
			// #8933: a reset/EOF on the established upstream connection failed this
			// request before the first client byte. The same account is still healthy
			// (the shared connection died), so replay once on a fresh connection
			// instead of turning the incident into an account failure / 502.
			if !connectionResetRetryUsed && !OpenAIAgentRecoveryNoReplay(ctx) && !openAIUpstreamRequestMayHaveReachedUpstreamViaPlugin(err) && openAIUpstreamResetRetryAllowed(
				c, upstreamReq, ctx, attemptOutputSizeBefore, isOpenAIUpstreamConnectionResetError(err),
			) {
				connectionResetRetryUsed = true
				logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Retrying once on the same account after upstream connection reset before any client output (account: %s): %v", account.Name, err)
				continue
			}
			// Transport-level failure (proxy/DNS/TCP/TLS — no HTTP response). Convert to
			// a failover so the handler switches to a healthy account, and temporarily
			// unschedule the account on durable faults (e.g. rejected proxy credentials).
			return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, err, false)
		}
		if headerGuard != nil {
			resp.Body = &openAIRequestContextReadCloser{ReadCloser: resp.Body, cleanup: headerGuard.close}
		}

		if filteredHost != "" && resp.StatusCode >= 300 && resp.StatusCode < 400 {
			_ = resp.Body.Close()
			if filteredRetry {
				return nil, requestFilteredFailure()
			}
			return nil, &UpstreamFailoverError{StatusCode: http.StatusBadGateway,
				Stage: GatewayFailureStageRequestCompatibility, Scope: GatewayFailureScopeRequest, NextAccountAction: NextAccountStop}
		}

		// Handle error response
		if resp.StatusCode >= 400 {
			respBody, errorBodyComplete := s.peekResponsesRejection(resp, account)
			if metered, terminal := groupFailoverHTTPError(c, account, resp, respBody, errorBodyComplete); terminal {
				_, failure := s.handleErrorResponse(ctx, resp, c, account, body, resolveOpenAIErrorSchedulingModel(billingModel, upstreamModel))
				return metered.httpResult(c, resp, body, reqStream, originalModel, upstreamModel, billingModel, startTime), failure
			}
			upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
			upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
			upstreamCode := extractUpstreamErrorCode(respBody)
			if !isControlledExperiment(ctx) && !openAIAgentRecoveryPreservesHistory(ctx) && !agentTaskRecoveryTried && s.isAgentIdentityAccount(ctx, account) && isAgentIdentityTaskInvalidHTTPResponse(resp.StatusCode, respBody) {
				agentTaskRecoveryTried = true
				expectedTaskID := account.GetCredential("task_id")
				if err := s.recoverAgentIdentityTask(ctx, account, expectedTaskID); err != nil {
					return nil, fmt.Errorf("agent identity task recovery failed: %w", err)
				}
				continue
			}
			respBody = s.redactAgentIdentitySensitiveBody(ctx, account, respBody)
			resp.Body = io.NopCloser(bytes.NewReader(respBody))
			if filteredHost != "" && resp.StatusCode == http.StatusBadRequest && s.requestFilteredSignal(c, respBody) {
				failure := requestFilteredFailure()
				if !errorBodyComplete || imageIntent || !OpenAIRequestFilteredReplaySafe(c, body) {
					failure.NextAccountAction = NextAccountStop
				}
				logger.WriteSinkEvent("info", requestFilteredAuditComponent, "rejected", nil)
				return nil, failure
			}
			if resp.StatusCode == http.StatusBadRequest && isOpenAIInvalidEncryptedContentError(upstreamCode, extractUpstreamErrorMessage(respBody)) {
				markInvalidEncryptedContentLineage("http", body, respBody)
				if retry, retryErr := recoverInvalidEncryptedContentHTTP(resp, respBody); retryErr != nil {
					return nil, retryErr
				} else if retry {
					continue
				}
				if next, clean, changed := s.prepareOpenAI400HistoryRecovery(ctx, c, account, body, nativeHTTPAttempts); changed {
					ctx, body = next, clean
					c.Request = c.Request.WithContext(next)
					requestView, reqBody = newOpenAIRequestView(body), nil
					rejectedFieldRetryState.remember(body)
					appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
						ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
						Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
						UpstreamStatusCode: resp.StatusCode, UpstreamRequestID: resp.Header.Get("x-request-id"),
						Kind: "retry", Reason: "encrypted_history_400_omitted",
						Message: "Eligible historical ciphertext omitted; one same-account recovery scheduled with context loss",
					})
					resetNativeSearchAttempt(c, account)
					continue
				}
				// The explicit error code takes precedence over arbitrary message
				// text. Do not borrow field/compact/failover retry budgets here.
				return s.handleErrorResponse(ctx, resp, c, account, body, resolveOpenAIErrorSchedulingModel(billingModel, upstreamModel))
			}
			if errorBodyComplete {
				if retryBody := effortAttempt.retry(ctx, c, body, resp.StatusCode, respBody); retryBody != nil {
					body = retryBody
					requestView, reqBody = newOpenAIRequestView(body), nil
					rejectedFieldRetryState.remember(body)
					continue
				}
				if failure := s.observeMediaRejection(ctx, c, account, body, resp.StatusCode, resp.Header, respBody, true); failure != nil {
					return nil, failure
				}
			}
			quotaRejected := errorBodyComplete && openAIAgentQuotaFailoverAllowed(ctx, account, resp.StatusCode, respBody)
			toolDecision := openAIToolResultHTTPDecision(ctx, c, account, resp, respBody, errorBodyComplete, nativeHTTPAttempts)
			if openAIAgentRecoveryPreservesHistory(ctx) && !quotaRejected && toolDecision == "" {
				return s.handleErrorResponse(ctx, resp, c, account, body, resolveOpenAIErrorSchedulingModel(billingModel, upstreamModel))
			}
			if !accountBoundHistoryRetryTried && isOpenAIAccountBoundHistoryError(resp.StatusCode, respBody) {
				accountBoundHistoryRetryTried = true
				retryBody, retry, retryErr := buildOpenAISelfContainedRetryBody(body)
				if retryErr != nil {
					return nil, retryErr
				}
				if retry {
					body = retryBody
					requestView = newOpenAIRequestView(body)
					reqBody = nil
					rejectedFieldRetryState.remember(body)
					logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Retrying non-WSv2 request once without account-bound history (account: %s)", account.Name)
					continue
				}
				logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Skip account-bound history retry because the request is not self-contained without it (account: %s)", account.Name)
			}
			if retryBody, reason, changed, retryErr := normalizeOpenAIResponsesRejectedFieldRetryBody(resp.StatusCode, body, respBody); retryErr != nil {
				return nil, fmt.Errorf("normalize rejected Responses field retry body: %w", retryErr)
			} else if !isControlledExperiment(ctx) && changed && !filteredRetry && rejectedFieldRetryState.Allow(retryBody) {
				body = retryBody
				requestView = newOpenAIRequestView(body)
				reqBody = nil
				logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Retrying non-WSv2 request after %s (account: %s)", reason, account.Name)
				continue
			}
			if retryBody, fallbackModel, retry := s.prepareOpenAICompactFallbackRetry(
				c, account, requestedModel, body, resp.StatusCode, upstreamMsg, respBody, compactModelFallbackRetried,
			); retry && toolDecision == "" && !isControlledExperiment(ctx) {
				s.appendOpenAICompactFallbackRetryOps(c, account, resp, respBody, upstreamMsg, false)
				fromModel := requestView.Model
				body = retryBody
				requestView = newOpenAIRequestView(body)
				reqBody = nil
				upstreamModel = fallbackModel
				compactModelFallbackRetried = true
				SetOpsUpstreamModel(c, fallbackModel)
				logger.LegacyPrintf(
					"service.openai_gateway",
					"[OpenAI] Retrying explicit compact request once with fallback model (account: %s, from: %s, to: %s, upstream_code: %s)",
					account.Name, fromModel, fallbackModel, upstreamCode,
				)
				continue
			}
			if !isClaudeSafeguardForAccount(account, resp.StatusCode, respBody, originalModel, billingModel, upstreamModel) &&
				s.shouldFailoverOpenAIUpstreamResponse(account, resp.StatusCode, upstreamMsg, respBody) {
				upstreamDetail := ""
				if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
					maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
					if maxBytes <= 0 {
						maxBytes = 2048
					}
					upstreamDetail = truncateString(string(respBody), maxBytes)
				}
				kind := "failover"
				if toolDecision == OpenAIToolResultDeliveryUnknown || toolDecision == OpenAIToolResultRouteBound {
					kind = "http_error"
				}
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  resp.Header.Get("x-request-id"),
					Kind:               kind,
					Reason:             string(toolDecision),
					Message:            upstreamMsg,
					Detail:             upstreamDetail,
				})

				if quotaRejected || toolDecision == OpenAIToolResultPoolRejected {
					if recovery := openAIAgentRecoveryFromContext(ctx); recovery.delivery != nil {
						if err := recovery.delivery.rejectBeforeExecution(); err != nil {
							return nil, err
						}
					}
				}
				shouldDisable := s.handleFailoverSideEffects(ctx, resp, account, respBody, upstreamModel)
				failover := s.newOpenAIHTTPAccountFailoverError(
					account,
					resp.StatusCode,
					resp.Header,
					respBody,
					upstreamMsg,
					shouldDisable,
					!shouldDisable && account.IsPoolMode() && (account.IsPoolModeRetryableStatus(resp.StatusCode) || isOpenAITransientProcessingError(resp.StatusCode, upstreamMsg, respBody)),
				)
				failover.QuotaRejectedBeforeExecution = quotaRejected
				if toolDecision != "" {
					s.applyOpenAIToolResultHTTPDecision(ctx, c, account, upstreamModel, failover, toolDecision)
				}
				return nil, failover
			}
			return s.handleErrorResponse(ctx, resp, c, account, body, resolveOpenAIErrorSchedulingModel(billingModel, upstreamModel))
		}
		defer func() { _ = resp.Body.Close() }()

		if mapping, ok := openAIResponsesClientToolMapping(c); ok && isEventStreamResponse(resp.Header) {
			maxLineSize := defaultMaxLineSize
			if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
				maxLineSize = s.cfg.Gateway.MaxLineSize
			}
			resp.Body = newResponsesClientToolStreamBody(resp.Body, mapping, maxLineSize, requesttiming.ResponseContext(ctx, resp))
		}

		serviceTier := normalizeOpenAIServiceTier(requestView.ServiceTier)
		// 上游接受后只保留计费需要的标量，避免响应处理期间继续保活完整 input/tools map。
		reqBody = nil

		// Handle normal response
		var usage *OpenAIUsage
		var firstTokenMs *int
		var clientDisconnected bool
		var downstreamDeliveryErr error
		agentCompleted := false
		responseID := ""
		imageCount := 0
		searchCount := 0
		var imageOutputSizes []string
		if reqStream {
			c.Set(openAIStreamEncryptedRejectionContextKey, []byte(nil))
			_ = takeOpenAIStreamInvalidEncryptedContent(c)
			streamCtx := ctx
			if account.Platform == PlatformOpenAI && !isControlledExperiment(ctx) && !httpInvalidEncryptedContentRetryTried {
				streamCtx = context.WithValue(ctx, openAIEncryptedContentRecoveryContextKey{}, openAIEncryptedContentRecoveryPolicy{body: body})
			}
			streamResult, err := s.handleStreamingResponseWithReasoning(streamCtx, resp, c, account, startTime, originalModel, upstreamModel, reasoningEffortValue)
			if phaseErr := openAIHTTPPhaseError(resp); phaseErr != nil {
				err = handleOpenAIHTTPPhaseError(c, account, phaseErr)
				if !APIKeyGroupFailoverFromContext(ctx).groupStream() {
					return nil, err
				}
			}

			var agentRecoveryErr *OpenAIAgentRecoveryError
			if streamResult != nil && errors.As(err, &agentRecoveryErr) {
				downstreamDeliveryErr = err
				streamResult.agentCompleted = false
				err = nil
			}
			if err != nil {
				if APIKeyGroupFailoverFromContext(ctx).groupStream() && streamResult != nil && mediaStreamHasUsage(streamResult.usage) {
					return &OpenAIForwardResult{
						RequestID: resp.Header.Get("x-request-id"), ResponseID: streamResult.responseID,
						Usage: *streamResult.usage, Model: originalModel, BillingModel: billingModel,
						UpstreamModel: upstreamModel, Stream: true, Duration: time.Since(startTime),
						FirstTokenMs: streamResult.firstTokenMs, ClientDisconnect: streamResult.clientDisconnect,
						ObservedUsageOnError: true, SLAExcluded: true,
						UpstreamHeaders: resp.Header, ImageCount: streamResult.imageCount,
						ImageOutputSizes: streamResult.imageOutputSizes, ReasoningEffort: reasoningEffort,
						UpstreamResponseModel:         observedUpstreamResponseModel(c),
						UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
						UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
						ServiceTier:                   resolvedOpenAIUpstreamServiceTier(c, serviceTier), streamReadIncomplete: true,
					}, err
				}
				var encryptedSignal *openAIEncryptedContentRecoverySignal
				if errors.As(err, &encryptedSignal) {
					markInvalidEncryptedContentLineage("http", body, encryptedSignal.payload)
					if retry, retryErr := recoverInvalidEncryptedContentHTTP(resp, encryptedSignal.payload); retryErr != nil {
						return nil, retryErr
					} else if retry {
						continue
					}
					// Cancellation can revoke recovery after the scanner's signal.
					if resp.Body != nil {
						_ = resp.Body.Close()
					}
					if ctx.Err() != nil {
						markInvalidEncryptedContentLineage("http", body, openAIStreamEncryptedRejection(c))
						return nil, ctx.Err()
					}
					// Preserve the actual upstream terminal if recovery is revoked.
					resp.Body = io.NopCloser(strings.NewReader("event: " + encryptedSignal.eventType + "\ndata: " + string(encryptedSignal.payload) + "\n\n"))
					_, err = s.handleStreamingResponseWithReasoning(ctx, resp, c, account, startTime, originalModel, upstreamModel, reasoningEffortValue)
					if err == nil {
						return nil, encryptedSignal
					}
				}
				if takeOpenAIStreamInvalidEncryptedContent(c) {
					markInvalidEncryptedContentLineage("http", body, openAIStreamEncryptedRejection(c))
				}
				// #8933: the upstream stream was reset after the connection was
				// established but before any byte reached the client. Replay once on
				// the same account; the reset is a transport incident, not an account
				// failure, so no failover/health bookkeeping is involved.
				var resetFailoverErr *UpstreamFailoverError
				if !connectionResetRetryUsed && !OpenAIAgentRecoveryNoReplay(ctx) && errors.As(err, &resetFailoverErr) && openAIUpstreamResetRetryAllowed(
					c, upstreamReq, ctx, attemptOutputSizeBefore, resetFailoverErr.ConnectionResetBeforeOutput,
				) {
					connectionResetRetryUsed = true
					if resp.Body != nil {
						_ = resp.Body.Close()
					}
					logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Retrying once on the same account after upstream stream connection reset before any client output (account: %s): %v", account.Name, err)
					continue
				}
				if signal, ok := asOpenAICompactFallbackSignal(err); ok {
					if retryBody, fallbackModel, retry := s.prepareOpenAICompactFallbackRetry(
						c, account, requestedModel, body, http.StatusBadRequest, signal.message, signal.payload, compactModelFallbackRetried,
					); retry && !openAIAgentRecoveryPreservesHistory(ctx) {
						s.appendOpenAICompactFallbackRetryOps(c, account, resp, signal.payload, signal.message, false)
						body = retryBody
						requestView = newOpenAIRequestView(body)
						upstreamModel = fallbackModel
						compactModelFallbackRetried = true
						SetOpsUpstreamModel(c, fallbackModel)
						continue
					}
					if resp.Body != nil {
						_ = resp.Body.Close()
					}
					compactResp, compactBody := openAICompactFallbackErrorResponse(resp, signal)
					if s.shouldFailoverOpenAIUpstreamResponse(account, compactResp.StatusCode, signal.message, compactBody) {
						appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
							ProxyID:            opsUpstreamProxyID(account),
							ProxyName:          opsUpstreamProxyName(account),
							Platform:           account.Platform,
							AccountID:          account.ID,
							AccountName:        account.Name,
							UpstreamStatusCode: compactResp.StatusCode,
							UpstreamRequestID:  compactResp.Header.Get("x-request-id"),
							Kind:               "failover",
							Message:            signal.message,
						})
						shouldDisable := s.handleFailoverSideEffects(ctx, compactResp, account, compactBody, upstreamModel)
						return nil, s.newOpenAIHTTPAccountFailoverError(
							account, compactResp.StatusCode, compactResp.Header, compactBody, signal.message, shouldDisable,
							!shouldDisable && account.IsPoolMode() && (account.IsPoolModeRetryableStatus(compactResp.StatusCode) || isOpenAITransientProcessingError(compactResp.StatusCode, signal.message, compactBody)),
						)
					}
					return s.handleErrorResponse(ctx, compactResp, c, account, body, resolveOpenAIErrorSchedulingModel(billingModel, upstreamModel))
				}
				return nil, err
			}
			clientDisconnected = streamResult.clientDisconnect
			agentCompleted = streamResult.agentCompleted
			usage = streamResult.usage
			firstTokenMs = streamResult.firstTokenMs
			responseID = strings.TrimSpace(streamResult.responseID)
			imageCount = streamResult.imageCount
			imageOutputSizes = streamResult.imageOutputSizes
			searchCount = streamResult.searchCount
		} else {
			nonStreamResult, err := s.handleNonStreamingResponse(ctx, resp, c, account, originalModel, upstreamModel)
			if phaseErr := openAIHTTPPhaseError(resp); phaseErr != nil {
				return nil, handleOpenAIHTTPPhaseError(c, account, phaseErr)
			}
			var deliveryErr *openAINonStreamingDeliveryError
			if nonStreamResult != nil && errors.As(err, &deliveryErr) {
				downstreamDeliveryErr = err
				var recoveryErr *OpenAIAgentRecoveryError
				clientDisconnected = !errors.As(err, &recoveryErr)
			} else if err != nil {
				if metered, ok := err.(*openAIMeteredFailure); ok {
					return metered.result(c, resp, originalModel, upstreamModel, billingModel, serviceTier, reasoningEffort, startTime), err
				}
				if signal, ok := asOpenAICompactFallbackSignal(err); ok {
					if retryBody, fallbackModel, retry := s.prepareOpenAICompactFallbackRetry(
						c, account, requestedModel, body, http.StatusBadRequest, signal.message, signal.payload, compactModelFallbackRetried,
					); retry && !openAIAgentRecoveryPreservesHistory(ctx) {
						s.appendOpenAICompactFallbackRetryOps(c, account, resp, signal.payload, signal.message, false)
						body = retryBody
						requestView = newOpenAIRequestView(body)
						upstreamModel = fallbackModel
						compactModelFallbackRetried = true
						SetOpsUpstreamModel(c, fallbackModel)
						continue
					}
				}
				return nil, err
			}
			usage = nonStreamResult.usage
			agentCompleted = nonStreamResult.agentCompleted
			responseID = strings.TrimSpace(nonStreamResult.responseID)
			imageCount = nonStreamResult.imageCount
			imageOutputSizes = nonStreamResult.imageOutputSizes
			searchCount = nonStreamResult.searchCount
		}
		s.bindHTTPResponseAccount(ctx, c, account, responseID)
		completeAgentRecovery(agentCompleted && !clientDisconnected && c.Request.Context().Err() == nil && !OpenAIHeaderWaitDisconnected(c))

		// Extract and save Codex usage snapshot from response headers (for OAuth accounts).
		// 排除 spark 影子:其 codex_* 仅由 QueryUsage(/wham/usage bengalfox)更新(外审第7轮 P1)。
		if account.UsesOpenAICodexProtocol() && !account.IsShadow() {
			if snapshot := ParseCodexRateLimitHeaders(resp.Header); snapshot != nil {
				s.updateCodexUsageSnapshot(ctx, account.ID, snapshot)
			}
		} else if account.IsShadow() && account.ParentAccountID != nil {
			notifyOpenAIAutoReset(*account.ParentAccountID)
		}

		if usage == nil {
			usage = &OpenAIUsage{}
		}

		forwardResult := &OpenAIForwardResult{
			RequestID:                     resp.Header.Get("x-request-id"),
			UpstreamHeaders:               resp.Header,
			ResponseID:                    responseID,
			Usage:                         *usage,
			Model:                         originalModel,
			BillingModel:                  billingModel,
			UpstreamModel:                 upstreamModel,
			UpstreamResponseModel:         observedUpstreamResponseModel(c),
			UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
			ServiceTier:                   resolvedOpenAIUpstreamServiceTier(c, serviceTier),
			ReasoningEffort:               reasoningEffort,
			Stream:                        reqStream,
			OpenAIWSMode:                  false,
			Duration:                      time.Since(startTime),
			FirstTokenMs:                  firstTokenMs,
			ClientDisconnect:              clientDisconnected,
		}
		if imageCount > 0 {
			forwardResult.ImageCount = imageCount
			forwardResult.ImageSize = imageSizeTier
			forwardResult.ImageInputSize = imageInputSize
			forwardResult.ImageOutputSizes = imageOutputSizes
			forwardResult.BillingModel = imageBillingModel
		}
		// Grok-native web_search / x_search / tool_search tool invocations (per-1k pricing).
		// Token cost still applies separately when usage is present; search is additive only
		// when search_price_per_1k is configured (nil price → $0 from CalculateSearchCost).
		if searchCount > 0 && account != nil && account.IsGrok() {
			forwardResult.SearchCount = searchCount
		}
		stampOpenAIResponsesUpstreamEndpoint(c, forwardResult)
		return forwardResult, downstreamDeliveryErr
	}
}

func shouldForwardOpenAIResponsesViaRawChatCompletions(account *Account) bool {
	if override := openAIModelProtocolOverride(account); override != "" {
		return override == APIProtocolChatCompletions
	}
	if account.IsCopilotSDKEnabled() {
		return false
	}
	if account == nil || account.Type != AccountTypeAPIKey {
		return false
	}
	if account.routesByModel() {
		// Model protocol_rules are the authority. Probe Extra must not collapse
		// Grok/GPT/Muse into Chat Completions.
		return false
	}
	if account.RoutesProtocolByInbound() {
		// 按入站协议分流的供应商（国产厂商等）：显式协议配置优先于异步探针
		// Extra；adaptive 仅在供应商有原生 Responses 端点时直转，否则回退
		// Chat Completions（如 GLM）。
		switch account.GetAPIProtocol() {
		case APIProtocolChatCompletions:
			return true
		case APIProtocolAdaptive:
			return !account.SupportsNativeCNResponses()
		default:
			return false
		}
	}
	if account.IsOllamaCloud() {
		// Ollama Cloud 无 protocol_rules：显式 CC 锁 CC，adaptive / responses
		// 走平台原生 Responses 端点（探针 Extra 不得把协议决策带偏）。
		switch account.GetAPIProtocol() {
		case APIProtocolChatCompletions:
			return true
		case APIProtocolAdaptive, APIProtocolResponses:
			return !account.SupportsNativeCNResponses()
		default:
			return false
		}
	}
	return !openai_compat.ShouldUseResponsesAPI(account.Extra)
}

// shouldForwardOpenAIResponsesViaChatCompletions 是 chat-completions 回退的统一
// 路由判定：账号级协议配置或探测结论要求回退，或者入站请求的形状是当前上游无法
// 正确处理的（见 shouldForwardDeepSeekResponsesLiteViaChatCompletions）。
func shouldForwardOpenAIResponsesViaChatCompletions(account *Account, body []byte) bool {
	if account.IsCopilotSDKEnabled() {
		return false
	}
	return shouldForwardOpenAIResponsesViaRawChatCompletions(account) ||
		shouldForwardDeepSeekResponsesLiteViaChatCompletions(account, body)
}

// shouldForwardDeepSeekResponsesLiteViaChatCompletions 报告走原生 Responses 的
// DeepSeek 语义上游是否应改走 chat 回退路径。
//
// DeepSeek 的 /responses 端点会接受 input[].additional_tools 并返回 200，但不会
// 解析其中的工具声明——模型侧等同于没有任何工具可用，只能把调用写进正文
// （DSML / <tool_call>{...}</tool_call>）。Codex 对 GPT 系模型名启用 Responses
// Lite 时正是这个形状；同一上游用原生模型名（工具走顶层 tools）时一切正常。
//
// 上游判定用 isDeepSeekResponsesUpstream，覆盖官方 DeepSeek 与把 deepseek-* 模型
// 挂在 platform=openai 下的聚合站（两者实测行为一致）。
//
// chat 回退路径的 apicompat.EffectiveResponsesTools 会把 additional_tools 提升为
// 顶层工具，namespace 子工具摊平后回程再还原为 custom_tool_call，因此这里对
// DeepSeek 语义上游显式绕开原生端点。
func shouldForwardDeepSeekResponsesLiteViaChatCompletions(account *Account, body []byte) bool {
	if account == nil || account.Type != AccountTypeAPIKey {
		return false
	}
	if !isDeepSeekResponsesUpstream(account, gjson.GetBytes(body, "model").String()) {
		return false
	}
	return openAIRequestBodyHasAdditionalTools(body)
}

// shouldForwardDeepSeekResponsesCompactViaChatCompletions 报告 DeepSeek 语义上游的
// remote compaction v2 请求是否应改走 chat 桥。DeepSeek /responses 不认识
// compaction_trigger，会把它当普通回合，返回 reasoning+message 而非 compaction
// item，Codex 判 fatal（got 0 items）。改走 chat 桥后在回程合成 compaction item。
func shouldForwardDeepSeekResponsesCompactViaChatCompletions(account *Account, body []byte) bool {
	if account == nil || account.Type != AccountTypeAPIKey {
		return false
	}
	if !isDeepSeekResponsesUpstream(account, gjson.GetBytes(body, "model").String()) {
		return false
	}
	return HasCompactionTriggerInInput(body)
}

// deepSeekAPIHost 是 DeepSeek 官方 API 主机名，Responses 与 Chat Completions 同址。
const deepSeekAPIHost = "api.deepseek.com"

// isDeepSeekResponsesUpstream 报告该账号当前是否会打到表现 DeepSeek 语义的上游：
// 原生 /responses 接受 input[].additional_tools 却静默忽略其中的工具声明，且
// /chat/completions 不接受 response_format=json_schema。
//
// 识别分两路：
//
//  1. 明确的 DeepSeek 上游：platform=deepseek 且使用原生 Responses 协议，或
//     platform=openai + base_url 指向 api.deepseek.com。后者是把 GPT 系模型名
//     映射到 DeepSeek 时的经典接入方式，此时 platform 字段不代表真实上游。
//  2. 本次请求实际转发到的模型属于 DeepSeek 模型族：部分聚合站（如 88api）用
//     platform=openai 接入、hostname 不是 api.deepseek.com，但 model_mapping 把
//     GPT 模型名映射到 deepseek-*。这类上游实测与官方 DeepSeek 表现一致，
//     不识别的话 Responses Lite 仍会退化成 DSML 正文。
//
// 第二路绑定到具体请求的模型（requestedModel 是客户端模型名，经该账号
// model_mapping 解析得到真正的出站模型），而不是账号的全部映射表：同一账号可能
// 既有映射到 DeepSeek 的模型、也有映射到其他上游的模型，只有前者需要这套处理。
func isDeepSeekResponsesUpstream(account *Account, requestedModel string) bool {
	if account == nil || account.Type != AccountTypeAPIKey {
		return false
	}
	if account.Platform == PlatformDeepseek {
		return account.UsesNativeCNResponses()
	}
	if !account.IsOpenAICompatible() {
		return false
	}
	if isDeepSeekAPIHost(account.GetOpenAIBaseURL()) {
		return true
	}
	return requestTargetsDeepSeekModel(account, requestedModel)
}

// isDeepSeekAPIHost 判断 base_url 是否指向 DeepSeek 官方 API。
// 用完整 hostname 比较，api.deepseek.com.evil.example 这类后缀伪造不会命中。
func isDeepSeekAPIHost(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), deepSeekAPIHost)
}

// requestTargetsDeepSeekModel 报告该账号把 requestedModel 转发到 DeepSeek 模型族。
//
// requestedModel 为空时无法做请求级判定，退回「账号是否含 DeepSeek 映射」的账号级
// 判定；调用方在能拿到模型名时都应传入。
func requestTargetsDeepSeekModel(account *Account, requestedModel string) bool {
	if account == nil {
		return false
	}
	requestedModel = strings.TrimSpace(requestedModel)
	if requestedModel != "" {
		return isDeepSeekModelName(account.GetMappedModel(requestedModel))
	}
	return accountMapsToDeepSeekModel(account)
}

// isDeepSeekModelName 判断模型名是否属于 DeepSeek 模型族。
func isDeepSeekModelName(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "deepseek-")
}

// accountMapsToDeepSeekModel 报告该账号的 model_mapping 是否包含 DeepSeek 模型。
// 供无法取得请求模型名的调用点使用（能力判定按候选账号逐个评估）。
func accountMapsToDeepSeekModel(account *Account) bool {
	if account == nil {
		return false
	}
	for _, upstream := range account.GetModelMapping() {
		if isDeepSeekModelName(upstream) {
			return true
		}
	}
	return false
}

// isDeepSeekSemanticsAccount 报告该账号整体上属于 DeepSeek 语义上游：platform 或
// hostname 命中 DeepSeek，或 model_mapping 含 deepseek-*（聚合站映射账号）。
//
// 用于只有账号、没有请求模型名的判定点（例如按候选账号逐个评估的端点能力检查）。
// 能拿到请求模型时应改用 requestTargetsDeepSeekModel 做更精确的请求级判定。
func isDeepSeekSemanticsAccount(account *Account) bool {
	if account == nil {
		return false
	}
	if account.Platform == PlatformDeepseek {
		return true
	}
	if !account.IsOpenAICompatible() {
		return false
	}
	if isDeepSeekAPIHost(account.GetOpenAIBaseURL()) {
		return true
	}
	return accountMapsToDeepSeekModel(account)
}

// shouldAdaptDeepSeekResponsesClientTools 决定是否在进入原生 DeepSeek Responses 前
// 改写 client-only 工具。需要走 Chat fallback 的请求（含 input[].additional_tools 的
// Responses Lite 形状）必须跳过：fallback 会从原始 body 重新计算 custom / tool_search /
// namespace 工具并正确还原 custom_tool_call，先行改写会丢失顶层 custom 映射，回程
// 降级成 function_call（Codex 判 unsupported call）。
func shouldAdaptDeepSeekResponsesClientTools(account *Account, body []byte, compactPath bool) bool {
	return account != nil &&
		account.Platform == PlatformDeepseek &&
		account.UsesNativeCNResponses() &&
		account.Type == AccountTypeAPIKey &&
		!compactPath &&
		!shouldForwardOpenAIResponsesViaChatCompletions(account, body) &&
		needsOpenAIResponsesClientToolAdaptation(body)
}

func (s *OpenAIGatewayService) buildUpstreamRequest(ctx context.Context, c *gin.Context, account *Account, body []byte, token string, isStream bool, promptCacheKey string, isCodexCLI bool) (*http.Request, error) {
	defer requesttiming.Observe(ctx, "build_upstream_request")()
	if account.IsSIWCEnabled() {
		return s.buildSIWCRequest(ctx, c, body, token)
	}
	if codexAccountIdentitySource(c, account).IsExcelOAuth() {
		return nil, errExcelOAuthRouteUnavailable
	}
	// Determine target URL based on account type
	var targetURL string
	switch account.Type {
	case AccountTypeOAuth:
		// OAuth accounts use ChatGPT internal API
		targetURL = chatgptCodexURL
	case AccountTypeSetupToken:
		if account.IsOpenAIOAuthLike() {
			targetURL = chatgptCodexURL
		} else {
			targetURL = openaiPlatformAPIURL
		}
	case AccountTypeAPIKey:
		// API Key accounts use Platform API or custom base URL
		baseURL := account.GetOpenAIBaseURL()
		if account.UsesNativeCNResponses() && account.IsAdaptiveAPIProtocol() {
			baseURL = account.GetCNProtocolBaseURL(APIProtocolResponses)
		}
		if baseURL == "" {
			if account.IsMultiProtocolAPIKey() {
				// 多协议网关缺 base 时必须显式失败：回落官方域名会把第三方 key
				// 明文发到 api.openai.com。
				return nil, fmt.Errorf("account %d has no openai responses base url", account.ID)
			}
			targetURL = openaiPlatformAPIURL
		} else {
			validatedURL, err := s.validateUpstreamBaseURL(baseURL)
			if err != nil {
				return nil, err
			}
			targetURL = buildOpenAIResponsesURLForPlatform(account.Platform, validatedURL)
		}
	default:
		targetURL = openaiPlatformAPIURL
	}
	targetURL = appendOpenAIResponsesRequestPathSuffix(targetURL, openAIResponsesRequestPathSuffix(c))

	// DeepSeek / Kimi / Ollama Cloud 原生 Responses 端点为无状态实现：强制
	// store=false、清除 previous_response_id；携带 conversation 时显式 400。
	body, err := normalizeDeepSeekResponsesRequestBodyChecked(account, body)
	if err != nil {
		var statelessErr *openAIResponsesStatelessFieldError
		if errors.As(err, &statelessErr) {
			respondOpenAIStatelessFieldError(c, statelessErr)
		}
		return nil, err
	}

	// Ollama Cloud 请求期定价预检：未定价模型在构造上游请求（即任何上游 I/O）之前
	// 显式 400，且 400 已由 helper 写出。非 UpstreamFailoverError ⇒ 不换号、不写账号处置。
	if err := s.enforceOllamaCloudRequestPricingPreflight(ctx, c, account, body); err != nil {
		return nil, err
	}

	req, err := newRecoveryWireRequest(withOAuth429WireBody(ctx, body), targetURL, body)
	if err != nil {
		return nil, err
	}
	req = req.WithContext(WithHTTPUpstreamProfile(req.Context(), HTTPUpstreamProfileOpenAI))

	// Build authentication for this request. Agent Identity signs a fresh
	// assertion here; OAuth/PAT/API-key keep their existing Bearer behavior.
	authHeaders, err := s.buildOpenAIAuthenticationHeaders(ctx, account, token)
	if err != nil {
		return nil, fmt.Errorf("build openai authentication headers: %w", err)
	}
	for key, values := range authHeaders {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}

	// Set headers specific to OAuth accounts (ChatGPT internal API)
	if account.UsesOpenAICodexProtocol() {
		req = req.WithContext(WithOpenAICodexHTTPRequest(req.Context()))
		// Required: set Host for ChatGPT API (must use req.Host, not Header.Set)
		req.Host = "chatgpt.com"
		if err := resolveAndSetOpenAIChatGPTAccountHeaders(ctx, s.accountRepo, req.Header, account); err != nil {
			return nil, fmt.Errorf("resolve chatgpt account headers: %w", err)
		}
	}

	// Whitelist passthrough headers
	for key, values := range c.Request.Header {
		lowerKey := strings.ToLower(key)
		if openaiAllowedHeaders[lowerKey] {
			for _, v := range values {
				req.Header.Add(key, v)
			}
		}
	}
	// 客户端回带的 x-codex-turn-state 若已知由其他账号铸造（failover 换号），
	// 剥离后再出站——异账号 blob 与本账号的（指纹收敛后）出站身份自相矛盾。
	s.guardOpenAICodexTurnStateEcho(c, account, req.Header)
	if recovery := openAIAgentRecoveryFromContext(ctx); recovery != nil && recovery.omittedHistory {
		req.Header.Del("x-codex-turn-state")
		req.Header.Del("conversation_id")
	}
	if err := s.applyOpenAICodexTicket(ctx, account, extractOpenAICodexTicketModel(body), req.Header); err != nil {
		return nil, err
	}
	if account.UsesOpenAICodexProtocol() {
		compatMessagesBridge := isOpenAICompatMessagesBridgeContext(c) || isOpenAICompatMessagesBridgeBody(body)
		// 清除客户端透传的 session 头，后续用隔离后的值重新设置，防止跨用户会话碰撞。
		clientConversationID := strings.TrimSpace(req.Header.Get("conversation_id"))
		req.Header.Del("conversation_id")
		req.Header.Del("session_id")

		if compatMessagesBridge {
			req.Header.Del("OpenAI-Beta")
			req.Header.Del("originator")
		} else {
			stripOpenAILegacyResponsesBeta(req.Header)
			req.Header.Set("originator", resolveOpenAIUpstreamOriginator(c, isCodexCLI))
		}
		apiKeyID := getAPIKeyIDFromContext(c)
		harvestSession := s.harvestPinnedSessionForModel(ctx, account, extractOpenAICodexTicketModel(body))
		sessionSeed := promptCacheKey
		if recovery := openAIAgentRecoveryFromContext(ctx); recovery != nil && recovery.omittedHistory && sessionSeed == "" && !isOpenAIResponsesCompactPath(c) {
			// An authorized readable rebuild needs a new upstream namespace even
			// for header-only clients. Use the ORIGINAL client identity, never an
			// old provider pointer. Ordinary requests retain their established
			// provider-session behavior.
			sessionSeed = extractClientSessionID(c.Request.Header)
		}
		if isOpenAIResponsesCompactPath(c) {
			req.Header.Set("accept", "application/json")
			if req.Header.Get("version") == "" {
				req.Header.Set("version", CodexCanonicalClientVersion())
			}
			if harvestSession == "" {
				compactSession := resolveOpenAICompactSessionID(c)
				req.Header.Set("session_id", isolateOpenAIUpstreamSessionID(apiKeyID, codexAccountIdentitySource(c, account), compactSession))
			}
		} else {
			req.Header.Set("accept", "text/event-stream")
		}
		if harvestSession != "" {
			req.Header.Set("session_id", harvestSession)
		} else if sessionSeed != "" {
			isolated := isolateOpenAIUpstreamSessionID(apiKeyID, codexAccountIdentitySource(c, account), sessionSeed)
			req.Header.Set("session_id", isolated)
			if !compatMessagesBridge || clientConversationID != "" {
				req.Header.Set("conversation_id", isolated)
			}
		}
	} else if isOpenAIResponsesCompactPath(c) {
		// compact 上游是 unary JSON 协议：API-key 账号也显式声明 Accept，
		// 避免 OpenAI 兼容网关按 SSE 返回（#3777 期望行为 4）。
		req.Header.Set("accept", "application/json")
	}

	// Apply custom User-Agent if configured
	customUA := account.GetOpenAIUserAgent()
	if customUA != "" {
		req.Header.Set("user-agent", customUA)
	}

	// 若开启 ForceCodexCLI，则强制将上游 User-Agent 伪装为规范 Codex 身份。
	// 用于网关未透传/改写 User-Agent 时，仍能命中 Codex 侧识别逻辑。
	if s.cfg != nil && s.cfg.Gateway.ForceCodexCLI {
		req.Header.Set("user-agent", CodexCanonicalUserAgent())
	}

	// 账号 namespace 不改变客户端身份基数，但确保 scheduler failover 后不会把
	// 同一组 Codex IDs 发送给另一份 OAuth 凭据。可选指纹收敛随后仍可覆盖这些值。
	if s.harvestPinnedSessionForModel(ctx, account, extractOpenAICodexTicketModel(body)) == "" {
		applyCodexAccountIdentityHeaders(req.Header, codexAccountIdentitySource(c, account), getAPIKeyIDFromContext(c))
		applyStagedCodexFingerprintHeaders(c, account, req.Header)
	}

	// 终态收口：强制统一 OAuth 出站身份（User-Agent / originator / version 同源自洽）。
	// 客户端自报身份不参与构造，浏览器型 UA 也因此不会再到达上游（原浏览器 UA 兜底已被吸收）。
	if account.UsesOpenAICodexProtocol() {
		enforceCodexIdentityHeadersWithUA(req.Header, s.codexIdentityOverrideUA(account))
	}

	// Ensure required headers exist
	if req.Header.Get("content-type") == "" {
		req.Header.Set("content-type", "application/json")
	}

	applyOpenAIAPIKeyIdentityHeaders(req.Header, account, s.codexIdentityOverrideUA(account))

	// 官方 OpenCode / Command Code 上游收敛为规范客户端 UA：客户端透传的编程库
	// UA 会命中其前置 Cloudflare bot 拦截（CF 1010/403），并被计入账号 403 strike。
	applyOpenCodeUpstreamUserAgent(account, targetURL, req.Header)

	// 账号级请求头覆写（仅 openai api_key 账号启用时生效；OAuth 路径 no-op）
	account.ApplyHeaderOverridesWithContext(req.Context(), req.Header)
	if account.QwenSessionCacheEnabled() {
		req.Header.Set("x-dashscope-session-cache", "enable")
	}
	applyOpenCodeSessionHeader(c, account, targetURL, req.Header, body, openCodeSessionHintBody(promptCacheKey))
	// x-codex-beta-features：按真实 Codex 的会话级行为补注（在账号级覆写之后，
	// 保证不被覆盖丢失）。
	applyOpenAICodexBetaFeatures(c, account, req.Header)
	setOpenAICodexRoutingHintFromBody(req.Header, account, body)
	logOpenAIRoutingDiagnosticsFromBody(ctx, account, "http", req.Header, body, "not_applicable")
	if c != nil && c.Request != nil {
		s.requestTimezoneHeaders(ctx, account, c.Request.Header, req.Header)
	}
	s.pinBoundCodexTicketHarvestIdentity(req, account)

	if err := applyMappedGPT55LiteCompatibility(req, account, body); err != nil {
		return nil, err
	}
	return withDeepseekWireFiles(req, account, APIProtocolResponses, body), nil
}

// codexIdentityOverrideUA 返回账号级显式配置的出站 User-Agent，供强制统一身份时作为覆写来源。
// ForceCodexCLI 语义是「强制使用 Codex CLI 身份」，等价于使用网关规范身份，故返回空串；
// 该优先级与历史行为一致（ForceCodexCLI 在账号自定义 UA 之后生效）。
func (s *OpenAIGatewayService) codexIdentityOverrideUA(account *Account) string {
	if account == nil {
		return ""
	}
	if s != nil && s.cfg != nil && s.cfg.Gateway.ForceCodexCLI {
		return ""
	}
	return account.GetOpenAIUserAgent()
}

// Header-only clients can have sticky scheduling without an upstream cache
// identity. Only use explicit session headers, never a content or request ID.
func responsesHeaderPromptCacheKey(c *gin.Context, apiKeyID int64) string {
	if apiKeyID <= 0 || GetOpenAIClientTransport(c) != OpenAIClientTransportHTTP || c.Request == nil || c.Request.URL == nil ||
		!strings.HasSuffix(strings.TrimRight(c.Request.URL.Path, "/"), "/responses") {
		return ""
	}
	session := sanitizeSessionID(explicitOpenAIHeaderSessionID(c))
	if session == "" {
		return ""
	}
	return deriveStableUUIDv4(fmt.Sprintf("sub2api:responses-cache:v1:%d:%s", apiKeyID, session))
}
