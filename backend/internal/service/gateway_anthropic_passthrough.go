package service

// Anthropic API-key passthrough forwards payload bytes unchanged. Usage is observed
// separately and must never control response delivery.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/gin-gonic/gin"
)

type anthropicPassthroughForwardInput struct {
	Body          []byte
	Parsed        *ParsedRequest
	RequestModel  string
	OriginalModel string
	RequestStream bool
	StartTime     time.Time
}

func (s *GatewayService) forwardAnthropicAPIKeyPassthrough(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	reqModel string,
	originalModel string,
	reqStream bool,
	startTime time.Time,
) (*ForwardResult, error) {
	return s.forwardAnthropicAPIKeyPassthroughWithInput(ctx, c, account, anthropicPassthroughForwardInput{
		Body:          body,
		RequestModel:  reqModel,
		OriginalModel: originalModel,
		RequestStream: reqStream,
		StartTime:     startTime,
	})
}

func (s *GatewayService) forwardAnthropicAPIKeyPassthroughWithInput(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	input anthropicPassthroughForwardInput,
) (*ForwardResult, error) {
	if c != nil && c.Writer.Written() {
		return nil, errors.New("cannot begin Anthropic payload passthrough after response commitment")
	}
	// Revalidate gateway protocol identity before sending, as on the legacy path.
	if account.gatewayProtocolSource != nil {
		latest, err := s.gatewayProtocolAccount(ctx, account.gatewayProtocolSource, "anthropic", account.gatewayProtocolModel)
		if err != nil {
			return nil, err
		}
		if openAITurnRouteFingerprint(latest) != openAITurnRouteFingerprint(account) {
			return nil, ErrGatewayAccountIdentity
		}
		account = latest
	}
	token, tokenType, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	if tokenType != "apikey" {
		return nil, fmt.Errorf("anthropic api key passthrough requires apikey token, got: %s", tokenType)
	}
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	// Validate the request with the live client context before dispatch.
	req, _, err := s.buildUpstreamRequestAnthropicAPIKeyPassthrough(WithHTTPUpstreamPayloadPreserved(WithHTTPUpstreamRedirectsDisabled(ctx)), c, account, input.Body, token)
	if err != nil {
		return nil, err
	}
	req.GetBody = nil // also disables transport-level replay of this POST
	if c != nil {
		c.Set("anthropic_passthrough", true)
		c.Set("anthropic_payload_passthrough", true)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	readCtx := req.Context()
	var disconnect context.CancelFunc
	if !input.RequestStream && NonStreamDisconnectDrainFromContext(ctx) != nil {
		// A failed client write can precede Request.Context cancellation. Either
		// signal starts the same bounded drain; neither starts another POST.
		clientCtx, notify := context.WithCancel(readCtx)
		defer notify()
		disconnect = notify
		base, release := detachStreamUpstreamContext(clientCtx, false)
		defer release()
		attempt, cancel := pkghttputil.NewUpstreamAttemptContext(base, pkghttputil.DefaultUpstreamDrainTimeout)
		defer cancel()
		readCtx = attempt
		req = req.WithContext(readCtx)
	}
	resp, err := s.httpUpstream.DoWithTLS(req, proxyURL, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
	s.rateLimitService.observeQualityResponse(req.Context(), account, resp, err)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		// The handler must terminate without inventing a frame or replaying a POST.
		if c != nil && !c.Writer.Written() {
			c.Status(http.StatusBadGateway)
			c.Writer.WriteHeaderNow()
		}
		if !errors.Is(err, context.Canceled) {
			scheduleOllamaCloudUsageActivity(s.deferredService, account)
		}
		InflightReservationFromContext(ctx).HoldUntilExpiry()
		return nil, errors.New("anthropic passthrough transport failed")
	}
	if resp == nil || resp.Body == nil {
		if c != nil && !c.Writer.Written() {
			c.Status(http.StatusBadGateway)
			c.Writer.WriteHeaderNow()
		}
		InflightReservationFromContext(ctx).HoldUntilExpiry()
		return nil, errors.New("anthropic passthrough: empty response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusForbidden {
		if err := s.interceptAnthropicPassthroughForbidden(ctx, c, account, resp, input.Body); err != nil {
			return nil, err
		}
	}
	if input.Parsed != nil && input.Parsed.OnUpstreamAccepted != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		input.Parsed.OnUpstreamAccepted()
	}
	observed, relayErr := s.relayAnthropicPayloadWithDrain(readCtx, ctx, disconnect, resp, c, account, input.RequestStream, input.StartTime)
	result := &ForwardResult{
		RequestID: resp.Header.Get("x-request-id"), UpstreamHeaders: resp.Header,
		Usage: *observed.usage, UsageUnavailable: observed.usageUnavailable,
		PassthroughUsage: observed.passthroughUsage,
		UsageIncomplete:  !observed.passthroughUsage.complete(), UpstreamHTTPStatus: resp.StatusCode,
		Model: input.OriginalModel, UpstreamModel: input.RequestModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
		Stream:                        input.RequestStream, Duration: time.Since(input.StartTime),
		FirstTokenMs: observed.firstTokenMs, ClientDisconnect: observed.clientDisconnect,
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Error responses cannot become success usage, including after disconnect.
		SetOpsUpstreamError(c, resp.StatusCode, "", "")
		scheduleOllamaCloudUsageActivity(s.deferredService, account)
		return result, fmt.Errorf("anthropic passthrough upstream status %d", resp.StatusCode)
	}
	return result, relayErr
}

func (s *GatewayService) buildUpstreamRequestAnthropicAPIKeyPassthrough(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	token string,
) (*http.Request, []byte, error) {
	if !account.IsAnthropicPayloadPassthroughEnabled() {
		return s.buildUpstreamRequestAnthropicAPIKeyCompatibility(ctx, c, account, body, token)
	}
	targetURL := claudeAPIURL
	anthropicBase := anthropicUpstreamBaseForAuth(account)
	if account.Type == AccountTypeAPIKey {
		protocolTargetURL, err := s.anthropicUpstreamTargetURL(account, "/v1/messages")
		if err != nil {
			return nil, nil, err
		}
		if protocolTargetURL != "" {
			targetURL = protocolTargetURL
		} else if account.Platform != PlatformAnthropic {
			return nil, nil, fmt.Errorf("account %d (%s) has no anthropic base url and cannot default to api.anthropic.com", account.ID, account.Platform)
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}

	if c != nil && c.Request != nil {
		for key, values := range c.Request.Header {
			lowerKey := strings.ToLower(strings.TrimSpace(key))
			if !allowedHeaders[lowerKey] {
				continue
			}
			wireKey := resolveWireCasing(key)
			for _, v := range values {
				addHeaderRaw(req.Header, wireKey, v)
			}
		}
	}

	// 覆盖入站鉴权残留，并注入上游认证
	req.Header.Del("authorization")
	req.Header.Del("x-api-key")
	req.Header.Del("x-goog-api-key")
	req.Header.Del("cookie")
	// Ollama Cloud Anthropic 兼容端点按实际 base_url 强制 Bearer（同上方
	// targetURL 的协议化 base 取值），其余保持 extra/default 行为。
	setAnthropicAPIKeyAuthHeader(req.Header, account, token, anthropicBase)

	if getHeaderRaw(req.Header, "content-type") == "" {
		setHeaderRaw(req.Header, "content-type", "application/json")
	}
	if getHeaderRaw(req.Header, "anthropic-version") == "" {
		setHeaderRaw(req.Header, "anthropic-version", "2023-06-01")
	}

	// Explicit account header policy remains effective; payload bytes never change.
	account.ApplyHeaderOverridesWithContext(req.Context(), req.Header)
	// Disable implicit transport decompression so the response entity is relayed
	// byte for byte, including when an upstream ignores the identity preference.
	req.Header.Set("Accept-Encoding", "identity")
	for _, value := range req.Header.Values("Connection") {
		for _, key := range strings.Split(value, ",") {
			req.Header.Del(strings.TrimSpace(key))
		}
	}
	for _, key := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Transfer-Encoding", "TE", "Trailer", "Upgrade", "Content-Length"} {
		req.Header.Del(key)
	}

	policyBody := bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	if err := checkAPIKeyLongContextBeforeForward(ctx, c, s.billingService, policyBody, gjson.GetBytes(policyBody, "model").String()); err != nil {
		return nil, nil, err
	}
	if err := s.verifyAnthropicDeepseekFiles(ctx, c, account, req.URL, policyBody); err != nil {
		return nil, nil, err
	}
	if isDeepseekOfficialHost(req.URL.String()) {
		req = req.WithContext(WithHTTPUpstreamRedirectsDisabled(req.Context()))
	}
	if original, ok := pkghttputil.OriginalMessagesPayload(ctx); ok && original.Encoding != "" && original.Encoding != "identity" {
		// Policies above inspect decoded bytes; only the transport uses the
		// original compressed entity and its Content-Encoding.
		req.Body = io.NopCloser(bytes.NewReader(original.Wire))
		req.ContentLength = int64(len(original.Wire))
		req.Header.Set("Content-Encoding", original.Encoding)
		req.GetBody = nil
		body = original.Wire
	}
	return req, body, nil
}

func (s *GatewayService) handleStreamingResponseAnthropicAPIKeyPassthrough(
	ctx context.Context,
	resp *http.Response,
	c *gin.Context,
	account *Account,
	startTime time.Time,
	model string,
) (*streamingResult, error) {
	if account.IsAnthropicPayloadPassthroughEnabled() {
		return s.relayAnthropicPayload(ctx, resp, c, account, true, startTime)
	}
	return s.handleStreamingResponseAnthropicAPIKeyCompatibility(ctx, resp, c, account, startTime, model)
}

func (s *GatewayService) handleStreamingResponseAnthropicAPIKeyCompatibility(ctx context.Context, resp *http.Response, c *gin.Context, account *Account, startTime time.Time, model string) (*streamingResult, error) {
	w := c.Writer
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, errors.New("streaming not supported")
	}

	writerSizeBeforeStream := w.Size()
	headersWritten := false
	streamCommitted := false
	commitHeaders := func() {
		if headersWritten {
			return
		}
		headersWritten = true
		writeAnthropicPassthroughResponseHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)

		contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
		if contentType == "" {
			contentType = "text/event-stream"
		}
		c.Header("Content-Type", contentType)
		if c.Writer.Header().Get("Cache-Control") == "" {
			c.Header("Cache-Control", "no-cache")
		}
		if c.Writer.Header().Get("Connection") == "" {
			c.Header("Connection", "keep-alive")
		}
		c.Header("X-Accel-Buffering", "no")
		if v := resp.Header.Get("x-request-id"); v != "" {
			c.Header("x-request-id", v)
		}
	}
	isClientUncommitted := func() bool {
		return !streamCommitted && w.Size() == writerSizeBeforeStream
	}

	usage := &ClaudeUsage{}
	var firstTokenMs *int
	clientDisconnected := false
	sawTerminalEvent := false
	sawInBandError := false
	sawNonPingData := false

	writeLineToClient := func(rawLine string) {
		if clientDisconnected {
			return
		}
		commitHeaders()
		streamCommitted = true
		restored := reverseToolNamesIfPresentString(c, rawLine)
		if _, err := io.WriteString(w, restored); err != nil {
			clientDisconnected = true
			logger.LegacyPrintf("service.gateway", "[Anthropic passthrough] Client disconnected during streaming, continue draining upstream for usage: account=%d", account.ID)
			return
		}
		if _, err := io.WriteString(w, "\n"); err != nil {
			clientDisconnected = true
			logger.LegacyPrintf("service.gateway", "[Anthropic passthrough] Client disconnected during streaming, continue draining upstream for usage: account=%d", account.ID)
		}
	}

	scanner := bufio.NewScanner(resp.Body)
	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	scanBuf := getSSEScannerBuf64K()
	scanner.Buffer(scanBuf[:0], maxLineSize)
	scanner.Split(newBoundedSSESplit(s.cfg, maxLineSize, nil))

	type scanEvent struct {
		line string
		err  error
	}
	events := make(chan scanEvent, 16)
	done := make(chan struct{})
	queueBudget := newSSEQueueBudget(s.cfg)
	sendEvent := func(ev scanEvent) bool {
		if !queueBudget.acquire(len(ev.line), done) {
			return false
		}
		select {
		case events <- ev:
			return true
		case <-done:
			queueBudget.release(len(ev.line))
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
	var intervalTicker *time.Ticker
	if streamInterval > 0 {
		intervalTicker = time.NewTicker(streamInterval)
		defer intervalTicker.Stop()
	}
	var intervalCh <-chan time.Time
	if intervalTicker != nil {
		intervalCh = intervalTicker.C
	}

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
	inPartialEvent := false
	clientModel := compositeClientModel(ctx, "")

	var pendingEventLines []string
	currentEventName := ""
	currentEventIsError := false
	currentEventHasErrorData := false
	currentEventErrorData := ""
	currentEventIsPing := false
	resetCurrentEvent := func() {
		pendingEventLines = pendingEventLines[:0]
		currentEventName = ""
		currentEventIsError = false
		currentEventHasErrorData = false
		currentEventErrorData = ""
		currentEventIsPing = false
		inPartialEvent = false
	}

	// finalizeInBandError 处理当前缓冲的带内 SSE 错误事件：
	//   - 无论响应是否已提交给客户端，均对账号执行错误策略（含池模式下的临时不可调度规则）；
	//   - 若响应尚未提交且语义状态码满足 failover 条件，返回 UpstreamFailoverError 供上层切号；
	//   - 否则将原始错误事件透传刷出给客户端并标记 ResponseCommitted，防止上层再补写通用 502 帧。
	finalizeInBandError := func(appendBlankLine bool) *UpstreamFailoverError {
		sawInBandError = true
		rawBody := []byte(strings.TrimSpace(currentEventErrorData))
		safeguardHit := MarkClaudeSafeguardError(c, claudeAccountPlatform(account), http.StatusOK, rawBody, usage)
		if !safeguardHit {
			semanticStatus := anthropicPassthroughStreamErrorStatus(rawBody)
			canFailover := s.shouldFailoverUpstreamError(semanticStatus)
			allowAccountPolicy := canFailover || semanticStatus == http.StatusPaymentRequired
			shouldDisable := s.applyAnthropicPassthroughStreamErrorSideEffects(ctx, c, account, semanticStatus, rawBody, model, allowAccountPolicy)

			if allowAccountPolicy {
				s.recordAnthropicPassthroughStreamErrorOps(c, account, resp, semanticStatus, rawBody)
			}

			if isClientUncommitted() && canFailover {
				return &UpstreamFailoverError{
					StatusCode:             semanticStatus,
					ResponseBody:           rawBody,
					RetryableOnSameAccount: !shouldDisable && account != nil && account.IsPoolMode() && account.IsPoolModeRetryableStatus(semanticStatus),
				}
			}
		} else if mark := GetOpsCyberPolicy(c); mark != nil {
			setOpsUpstreamError(c, http.StatusBadRequest, mark.Message, truncateString(string(rawBody), 2048))
		}

		for _, pending := range pendingEventLines {
			writeLineToClient(pending)
		}
		if appendBlankLine && !clientDisconnected {
			writeLineToClient("")
			if !clientDisconnected {
				flusher.Flush()
				lastDataAt = time.Now()
				resetKeepaliveTimer()
			}
		}
		if c != nil && streamCommitted {
			MarkResponseCommitted(c)
		}
		return nil
	}

	for {
		select {
		case ev, ok := <-events:
			if ok {
				queueBudget.release(len(ev.line))
			}
			if !ok {
				if currentEventIsError {
					if failoverErr := finalizeInBandError(false); failoverErr != nil {
						return nil, failoverErr
					}
					resetCurrentEvent()
				} else if len(pendingEventLines) > 0 && (!isClientUncommitted() || (!currentEventIsPing && !sseLinesOnlyComments(pendingEventLines))) {
					for _, pending := range pendingEventLines {
						writeLineToClient(pending)
					}
					resetCurrentEvent()
				}
				if !clientDisconnected && streamCommitted {
					// 兜底补刷，确保最后一个未以空行结尾的事件也能及时送达客户端。
					flusher.Flush()
				}
				if !sawTerminalEvent {
					if clientDisconnected && streamInterval > 0 {
						lastRead := time.Unix(0, atomic.LoadInt64(&lastReadAt))
						if time.Since(lastRead) >= streamInterval {
							return &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: true}, fmt.Errorf("stream usage incomplete after timeout")
						}
					}
					if !sawInBandError && !clientDisconnected && !sawNonPingData && !usage.hasObservedTokens() {
						emptyBody := []byte(anthropicEmptyStreamErrorJSON)
						shouldDisable := s.applyAnthropicPassthroughStreamTempUnsched(ctx, c, account, http.StatusBadGateway, emptyBody, model)
						s.recordAnthropicPassthroughStreamErrorOps(c, account, resp, http.StatusBadGateway, emptyBody)
						if isClientUncommitted() {
							return nil, &UpstreamFailoverError{
								StatusCode:             http.StatusBadGateway,
								ResponseBody:           emptyBody,
								RetryableOnSameAccount: !shouldDisable && account != nil && account.IsPoolMode() && account.IsPoolModeRetryableStatus(http.StatusBadGateway),
							}
						}
					}
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: clientDisconnected}, fmt.Errorf("stream usage incomplete: missing terminal event")
				}
				return &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: clientDisconnected}, nil
			}
			if ev.err != nil {
				if sawTerminalEvent {
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: clientDisconnected}, nil
				}
				if clientDisconnected {
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: true}, fmt.Errorf("stream usage incomplete after disconnect: %w", ev.err)
				}
				if errors.Is(ev.err, context.Canceled) || errors.Is(ev.err, context.DeadlineExceeded) {
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: true}, fmt.Errorf("stream usage incomplete: %w", ev.err)
				}
				if errors.Is(ev.err, bufio.ErrTooLong) {
					logger.LegacyPrintf("service.gateway", "[Anthropic passthrough] SSE line too long: account=%d max_size=%d error=%v", account.ID, maxLineSize, ev.err)
					return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, ev.err
				}
				if currentEventIsError {
					if failoverErr := finalizeInBandError(false); failoverErr != nil {
						return nil, failoverErr
					}
					resetCurrentEvent()
					if !clientDisconnected && streamCommitted {
						flusher.Flush()
					}
				}
				return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, fmt.Errorf("stream read error: %w", ev.err)
			}

			line := ev.line
			if line == "" {
				if currentEventIsError {
					if failoverErr := finalizeInBandError(true); failoverErr != nil {
						return nil, failoverErr
					}
					resetCurrentEvent()
					continue
				}
				if isClientUncommitted() && (len(pendingEventLines) == 0 || currentEventIsPing || sseLinesOnlyComments(pendingEventLines)) {
					// 首条有效内容到达前的上游 ping / 注释 / 前导空行不提交响应头，保留切号窗口。
					resetCurrentEvent()
					continue
				}
				for _, pending := range pendingEventLines {
					writeLineToClient(pending)
				}
				resetCurrentEvent()
				if !clientDisconnected {
					writeLineToClient("")
					if !clientDisconnected {
						// 按 SSE 事件边界刷出，减少每行 flush 带来的 syscall 开销。
						flusher.Flush()
						lastDataAt = time.Now()
						resetKeepaliveTimer()
					}
				}
				continue
			}

			if data, ok := extractAnthropicSSEDataLine(line); ok {
				trimmed := strings.TrimSpace(data)
				dataType := ""
				if trimmed != "" && trimmed != "[DONE]" && strings.HasPrefix(trimmed, "{") {
					dataType = strings.TrimSpace(gjson.Get(trimmed, "type").String())
				}
				if currentEventIsError || strings.EqualFold(dataType, "error") {
					currentEventIsError = true
					currentEventHasErrorData = true
					currentEventIsPing = false
					if trimmed != "" && len(currentEventErrorData) < tempUnschedBodyMaxBytes {
						if currentEventErrorData == "" {
							currentEventErrorData = trimmed
						} else {
							currentEventErrorData += "\n" + trimmed
						}
					}
					pendingEventLines = append(pendingEventLines, line)
					inPartialEvent = true
					continue
				}
				isPingEvent := strings.EqualFold(dataType, "ping") || (dataType == "" && currentEventIsPing)
				if isClientUncommitted() && isPingEvent {
					currentEventIsPing = true
					pendingEventLines = append(pendingEventLines, line)
					inPartialEvent = true
					continue
				}

				if !isPingEvent {
					currentEventIsPing = false
					sawNonPingData = true
				}
				observer.ObserveAnthropic([]byte(trimmed))
				parseSSEUsagePassthrough(data, usage)
				if MarkClaudeRefusalPayload(c, claudeAccountPlatform(account), []byte(trimmed), usage) {
					UpdateOpsCyberPolicyUsage(c, usage.InputTokens+usage.CacheCreationInputTokens+usage.CacheReadInputTokens, usage.OutputTokens)
				}
				if anthropicStreamEventIsTerminal("", trimmed) {
					sawTerminalEvent = true
				}
				if firstTokenMs == nil && trimmed != "" && trimmed != "[DONE]" {
					ms := int(time.Since(startTime).Milliseconds())
					firstTokenMs = &ms
				}

				if clientModel != "" && dataType == "message_start" && gjson.Get(data, "message.model").Exists() {
					if rewritten, err := sjson.Set(data, "message.model", clientModel); err == nil {
						line = "data: " + rewritten
					}
				}

				for _, pending := range pendingEventLines {
					writeLineToClient(pending)
				}
				pendingEventLines = pendingEventLines[:0]
				writeLineToClient(line)
				inPartialEvent = true
				continue
			}

			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "event:") {
				currentEventName = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
				currentEventIsPing = strings.EqualFold(currentEventName, "ping")
				currentEventIsError = currentEventHasErrorData || strings.EqualFold(currentEventName, "error")
				if anthropicStreamEventIsTerminal(currentEventName, "") {
					sawTerminalEvent = true
				}
				pendingEventLines = append(pendingEventLines, line)
				inPartialEvent = true
				continue
			}

			if isClientUncommitted() || currentEventIsError || len(pendingEventLines) > 0 {
				pendingEventLines = append(pendingEventLines, line)
				inPartialEvent = true
				continue
			}

			writeLineToClient(line)
			inPartialEvent = true

		case <-intervalCh:
			lastRead := time.Unix(0, atomic.LoadInt64(&lastReadAt))
			if time.Since(lastRead) < streamInterval {
				continue
			}
			if clientDisconnected {
				return &streamingResult{usage: usage, firstTokenMs: firstTokenMs, clientDisconnect: true}, fmt.Errorf("stream usage incomplete after timeout")
			}
			logger.LegacyPrintf("service.gateway", "[Anthropic passthrough] Stream data interval timeout: account=%d model=%s interval=%s", account.ID, model, streamInterval)
			if s.rateLimitService != nil {
				s.rateLimitService.HandleStreamTimeout(ctx, account, model)
			}
			return &streamingResult{usage: usage, firstTokenMs: firstTokenMs}, fmt.Errorf("stream data interval timeout")

		case <-keepaliveCh:
			if clientDisconnected {
				continue
			}
			if inPartialEvent {
				resetKeepaliveTimer()
				continue
			}
			if time.Since(lastDataAt) < keepaliveInterval {
				resetKeepaliveTimer()
				continue
			}
			commitHeaders()
			streamCommitted = true
			if _, err := fmt.Fprint(w, "event: ping\ndata: {\"type\": \"ping\"}\n\n"); err != nil {
				clientDisconnected = true
				logger.LegacyPrintf("service.gateway", "[Anthropic passthrough] Client disconnected during keepalive ping, continue draining upstream for usage: account=%d", account.ID)
				continue
			}
			flusher.Flush()
			lastDataAt = time.Now()
			resetKeepaliveTimer()
		}
	}
}

const anthropicEmptyStreamErrorJSON = `{"type":"error","error":{"type":"upstream_error","message":"Upstream stream ended without a response"}}`

var anthropicStreamErrorStatusPaths = []string{
	"error.status_code",
	"error.status",
	"status_code",
	"status",
}

// anthropicPassthroughStreamErrorStatus 从 Anthropic 带内 SSE error JSON 提取语义 HTTP 状态码：
// 优先使用载荷显式携带的 4xx/5xx 状态码，否则按 error.type / error.code 归类，默认 502。
func anthropicPassthroughStreamErrorStatus(payload []byte) int {
	if len(payload) > 0 {
		for _, path := range anthropicStreamErrorStatusPaths {
			if status := int(gjson.GetBytes(payload, path).Int()); status >= 400 && status <= 599 {
				return status
			}
		}
		errType := strings.ToLower(strings.TrimSpace(gjson.GetBytes(payload, "error.type").String()))
		errCode := strings.ToLower(strings.TrimSpace(gjson.GetBytes(payload, "error.code").String()))
		switch errType {
		case "overloaded_error":
			return 529
		case "rate_limit_error":
			return http.StatusTooManyRequests
		case "authentication_error":
			return http.StatusUnauthorized
		case "permission_error":
			return http.StatusForbidden
		case "billing_error":
			return http.StatusPaymentRequired
		case "not_found_error":
			return http.StatusNotFound
		case "request_too_large":
			return http.StatusRequestEntityTooLarge
		case "invalid_request_error":
			return http.StatusBadRequest
		}
		switch errCode {
		case "gateway_concurrency_limit", "rate_limit_exceeded":
			return http.StatusTooManyRequests
		case "overloaded", "overloaded_error":
			return 529
		}
	}
	return http.StatusBadGateway
}

func sseLinesOnlyComments(lines []string) bool {
	if len(lines) == 0 {
		return false
	}
	for _, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), ":") {
			return false
		}
	}
	return true
}

func anthropicPassthroughAccountStateContext(ctx context.Context, c *gin.Context) (context.Context, context.CancelFunc) {
	baseCtx := ctx
	if baseCtx == nil && c != nil && c.Request != nil {
		baseCtx = c.Request.Context()
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(baseCtx), 5*time.Second)
}

// applyAnthropicPassthroughStreamErrorSideEffects 对带内 SSE 错误执行账号侧错误策略：
// 满足 failover 条件的状态码走 HandleUpstreamError（兼容池模式下的临时不可调度规则及模型级作用域），
// 其余状态码仅评估显式配置的临时不可调度规则。
func (s *GatewayService) applyAnthropicPassthroughStreamErrorSideEffects(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	statusCode int,
	payload []byte,
	model string,
	allowAccountPolicy bool,
) bool {
	if s == nil || s.rateLimitService == nil || s.rateLimitService.accountRepo == nil || account == nil {
		return false
	}
	if !allowAccountPolicy {
		return s.applyAnthropicPassthroughStreamTempUnsched(ctx, c, account, statusCode, payload, model)
	}
	stateCtx, cancel := anthropicPassthroughAccountStateContext(ctx, c)
	defer cancel()
	// 传入空响应头，避免将外层 HTTP 200 的正常头当作错误限流头解析。
	return s.rateLimitService.HandleUpstreamError(stateCtx, account, statusCode, http.Header{}, payload, model)
}

// applyAnthropicPassthroughStreamTempUnsched 仅评估账号显式配置的临时不可调度规则，
// 遵循 ShouldHandleErrorCode 与 tempUnschedRulesApply 门控，不触发默认永久停用。
func (s *GatewayService) applyAnthropicPassthroughStreamTempUnsched(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	statusCode int,
	payload []byte,
	model string,
) bool {
	if s == nil || s.rateLimitService == nil || s.rateLimitService.accountRepo == nil || account == nil || !account.IsTempUnschedulableEnabled() {
		return false
	}
	if !account.ShouldHandleErrorCode(statusCode) || !tempUnschedRulesApply(account, statusCode, payload, model) {
		return false
	}
	stateCtx, cancel := anthropicPassthroughAccountStateContext(ctx, c)
	defer cancel()
	stateCtx = withTempUnschedulableModel(stateCtx, []string{model})
	return s.rateLimitService.tryTempUnschedulable(stateCtx, account, statusCode, payload, model)
}

func (s *GatewayService) recordAnthropicPassthroughStreamErrorOps(
	c *gin.Context,
	account *Account,
	resp *http.Response,
	semanticStatus int,
	rawBody []byte,
) {
	upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(rawBody)))
	upstreamDetail := ""
	if s != nil && s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
		if maxBytes <= 0 {
			maxBytes = 2048
		}
		upstreamDetail = truncateString(string(rawBody), maxBytes)
	}
	reqID := ""
	if resp != nil {
		reqID = resp.Header.Get("x-request-id")
	}
	var accountID int64
	var accountName, platform string
	if account != nil {
		accountID = account.ID
		accountName = account.Name
		platform = account.Platform
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           platform,
		AccountID:          accountID,
		AccountName:        accountName,
		UpstreamStatusCode: semanticStatus,
		UpstreamRequestID:  reqID,
		Passthrough:        true,
		Kind:               "stream_error",
		Message:            upstreamMsg,
		Detail:             upstreamDetail,
	})
	logger.LegacyPrintf("service.gateway",
		"[Anthropic passthrough] SSE error event in stream: Account=%d(%s) Status=%d RequestID=%s Body=%s",
		accountID, accountName, semanticStatus, reqID, truncateString(string(rawBody), 1000),
	)
}

func extractAnthropicSSEDataLine(line string) (string, bool) {
	if !strings.HasPrefix(line, "data:") {
		return "", false
	}
	start := len("data:")
	for start < len(line) {
		if line[start] != ' ' && line[start] != '\t' {
			break
		}
		start++
	}
	return line[start:], true
}

// parseSSEUsagePassthrough 从 Anthropic SSE data 行提取 usage（包级函数：
// Anthropic 平台 passthrough 与国产供应商原生 Anthropic 直通共用）。
func parseSSEUsagePassthrough(data string, usage *ClaudeUsage) {
	if usage == nil || data == "" || data == "[DONE]" || !jsonStringMayContain(data, `"usage"`) {
		return
	}

	parsed := gjson.Parse(data)
	switch parsed.Get("type").String() {
	case "message_start":
		msgUsage := parsed.Get("message.usage")
		if msgUsage.Exists() {
			if tokens := int(msgUsage.Get("input_tokens").Int()); tokens > 0 {
				usage.InputTokens = tokens
			}
			if tokens := int(msgUsage.Get("output_tokens").Int()); tokens > 0 {
				usage.OutputTokens = tokens
			}

			mergeRawAnthropicCacheCreationUsage(msgUsage, usage)
		}
	case "message_delta":
		deltaUsage := parsed.Get("usage")
		if deltaUsage.Exists() {
			usage.observeCompactionUsage(deltaUsage)
			if v := deltaUsage.Get("input_tokens").Int(); v > 0 {
				usage.InputTokens = int(v)
			}
			if v := deltaUsage.Get("output_tokens").Int(); v > 0 {
				usage.OutputTokens = int(v)
			}
			mergeRawAnthropicCacheCreationUsage(deltaUsage, usage)
		}
	default:
		usageNode := parsed.Get("usage")
		if !usageNode.Exists() || usageNode.Type == gjson.Null {
			usageNode = parsed.Get("message.usage")
		}
		mergeRawAnthropicCacheCreationUsage(usageNode, usage)
	}

	// Kimi's Anthropic-compatible stream uses input_tokens with two meanings:
	// message_start reports total prompt input, while message_delta reports only
	// uncached input. prompt_tokens remains the total in both events. Normalize
	// to ClaudeUsage's mutually-exclusive buckets so downstream billing does not
	// subtract cache tokens from an already-uncached value.
	usageNode := parsed.Get("usage")
	if parsed.Get("type").String() == "message_start" {
		usageNode = parsed.Get("message.usage")
	}
	if !usageNode.Exists() || usageNode.Type == gjson.Null {
		usageNode = parsed.Get("message.usage")
	}
	for _, path := range []string{"cache_read_input_tokens", "cached_tokens", "prompt_tokens_details.cached_tokens", "prompt_cache_hit_tokens"} {
		if value := usageNode.Get(path); value.Exists() && value.Type != gjson.Null {
			if tokens := int(value.Int()); tokens > 0 {
				usage.CacheReadInputTokens = tokens
				break
			}
		}
	}
	normalizeAnthropicCompatiblePromptUsage(usageNode, usage)
}

// normalizeAnthropicCompatiblePromptUsage converts provider-native OpenAI-style
// prompt/cache fields into Claude's mutually-exclusive usage buckets. Native
// Anthropic responses do not expose these aliases and are left alone.
func normalizeAnthropicCompatiblePromptUsage(usageNode gjson.Result, usage *ClaudeUsage) bool {
	if usage == nil || !usageNode.Exists() {
		return false
	}
	promptTokens := usageNode.Get("prompt_tokens")
	promptCacheHitTokens := usageNode.Get("prompt_cache_hit_tokens")
	promptCacheMissTokens := usageNode.Get("prompt_cache_miss_tokens")
	if (!promptTokens.Exists() || promptTokens.Int() <= 0) &&
		!promptCacheHitTokens.Exists() && !promptCacheMissTokens.Exists() && !usage.promptTotalPresent {
		return false
	}

	cacheReadTokens := usage.CacheReadInputTokens
	for _, path := range []string{"cache_read_input_tokens", "cached_tokens", "prompt_tokens_details.cached_tokens", "prompt_cache_hit_tokens"} {
		if value := usageNode.Get(path); value.Exists() && value.Type != gjson.Null {
			cacheReadTokens = max(int(value.Int()), 0)
			if cacheReadTokens > 0 {
				break
			}
		}
	}

	mergeRawAnthropicCacheCreationUsage(usageNode, usage)
	if cacheReadTokens > 0 || usage.CacheReadInputTokens <= 0 {
		usage.CacheReadInputTokens = cacheReadTokens
	}
	var cacheMissTokens *int
	if promptCacheMissTokens.Exists() && promptCacheMissTokens.Type != gjson.Null {
		value := int(promptCacheMissTokens.Int())
		cacheMissTokens = &value
	}
	normalizeAnthropicPromptTotal(usage, int(promptTokens.Int()), cacheMissTokens)
	return true
}

func parseClaudeUsageFromResponseBody(body []byte) *ClaudeUsage {
	usage := &ClaudeUsage{}
	if len(body) == 0 {
		return usage
	}

	parsed := gjson.ParseBytes(body)
	usageNode := parsed.Get("usage")
	if !usageNode.Exists() {
		return usage
	}

	usage.InputTokens = int(usageNode.Get("input_tokens").Int())
	usage.OutputTokens = int(usageNode.Get("output_tokens").Int())
	usage.CacheReadInputTokens = int(usageNode.Get("cache_read_input_tokens").Int())

	mergeRawAnthropicCacheCreationUsage(usageNode, usage)
	if usage.CacheReadInputTokens == 0 {
		if cached := usageNode.Get("cached_tokens").Int(); cached > 0 {
			usage.CacheReadInputTokens = int(cached)
		}
	}
	normalizeAnthropicCompatiblePromptUsage(usageNode, usage)
	usage.observeCompactionUsage(usageNode)
	return usage
}

// invalidNonStreamingJSONFailoverError 把"上游 2xx 返回非 JSON body"归一为
// failover 错误（包级函数：Anthropic 平台 passthrough 与国产供应商原生
// Anthropic 直通共用）。
func invalidNonStreamingJSONFailoverError(
	ctx context.Context,
	rateLimitService *RateLimitService,
	resp *http.Response,
	account *Account,
	body []byte,
	parseErr error,
	requestedModel ...string,
) error {
	const statusCode = http.StatusBadGateway

	accountID := int64(0)
	accountName := ""
	retryableOnSameAccount := false
	if account != nil {
		accountID = account.ID
		accountName = account.Name
		retryableOnSameAccount = account.IsPoolMode() && account.IsPoolModeRetryableStatus(statusCode)
	}

	logger.LegacyPrintf(
		"service.gateway",
		"Account %d(%s): upstream returned non-JSON 2xx response, attempting failover: status=%d request_id=%s error=%v",
		accountID,
		accountName,
		resp.StatusCode,
		resp.Header.Get("x-request-id"),
		parseErr,
	)

	if rateLimitService != nil && account != nil {
		if len(requestedModel) > 0 {
			rateLimitService.HandleUpstreamError(ctx, account, statusCode, resp.Header, body, requestedModel[0])
		} else {
			rateLimitService.HandleUpstreamError(ctx, account, statusCode, resp.Header, body)
		}
	}

	return &UpstreamFailoverError{
		StatusCode:             statusCode,
		ResponseBody:           body,
		ResponseHeaders:        resp.Header,
		RetryableOnSameAccount: retryableOnSameAccount,
	}
}

func (s *GatewayService) handleNonStreamingResponseAnthropicAPIKeyPassthrough(
	ctx context.Context,
	resp *http.Response,
	c *gin.Context,
	account *Account,
) (*ClaudeUsage, error) {
	if account.IsAnthropicPayloadPassthroughEnabled() {
		result, err := s.relayAnthropicPayload(ctx, resp, c, account, false, time.Now())
		if result.usageUnavailable {
			return nil, err
		}
		return result.usage, err
	}
	return s.handleNonStreamingResponseAnthropicAPIKeyCompatibility(ctx, resp, c, account)
}

func (s *GatewayService) handleNonStreamingResponseAnthropicAPIKeyCompatibility(ctx context.Context, resp *http.Response, c *gin.Context, account *Account) (*ClaudeUsage, error) {
	if s.rateLimitService != nil {
		s.rateLimitService.UpdateSessionWindow(ctx, account, resp.Header)
	}

	body, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, anthropicTooLargeError)
	if err != nil {
		return nil, err
	}
	observer := upstreamResponseModelObserverFromContext(c)
	if observer == nil {
		observer = beginUpstreamResponseModelObservation(c)
	}
	observer.ObserveAnthropic(body)

	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		var raw json.RawMessage
		if err := json.Unmarshal(body, &raw); err != nil {
			return nil, invalidNonStreamingJSONFailoverError(ctx, s.rateLimitService, resp, account, body, err)
		}
	}

	usage := parseClaudeUsageFromResponseBody(body)
	MarkClaudeRefusalPayload(c, claudeAccountPlatform(account), body, usage)
	if IsForceCacheBilling(ctx) && usage.InputTokens > 0 {
		body, err = classifyAnthropicResponseInputAsCacheRead(body, usage)
		if err != nil {
			return nil, err
		}
	}

	writeAnthropicPassthroughResponseHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/json"
	}
	body = restoreCompositeClientModel(ctx, body)
	body = reverseToolNamesIfPresent(c, body)
	c.Data(resp.StatusCode, contentType, body)
	return usage, nil
}

func classifyAnthropicResponseInputAsCacheRead(body []byte, usage *ClaudeUsage) ([]byte, error) {
	classified, err := sjson.SetBytes(body, "usage.input_tokens", 0)
	if err != nil {
		return nil, fmt.Errorf("classify forced cache billing input tokens: %w", err)
	}
	classified, err = sjson.SetBytes(classified, "usage.cache_read_input_tokens", usage.CacheReadInputTokens+usage.InputTokens)
	if err != nil {
		return nil, fmt.Errorf("classify forced cache billing cache read tokens: %w", err)
	}
	return classified, nil
}

func writeAnthropicPassthroughResponseHeaders(dst http.Header, src http.Header, filter *responseheaders.CompiledHeaderFilter) {
	if dst == nil || src == nil {
		return
	}
	if filter != nil {
		responseheaders.WriteFilteredHeaders(dst, src, filter)
		return
	}
	if v := strings.TrimSpace(src.Get("Content-Type")); v != "" {
		dst.Set("Content-Type", v)
	}
	if v := strings.TrimSpace(src.Get("x-request-id")); v != "" {
		dst.Set("x-request-id", v)
	}
}
