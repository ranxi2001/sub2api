package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const claudeRecoveryHold = 300 * time.Second
const claudeRecoveryKeepalive = 10 * time.Second
const claudeToolRecoveryResentKey = "claude_tool_recovery_resent"

// This request-level budget survives handing the response back to either SSE
// reader and the outer failover loop. Consume it before starting the resend,
// including when that send never produces a usable response.
func claudeToolRecoveryResent(c *gin.Context) bool {
	return c != nil && c.GetBool(claudeToolRecoveryResentKey)
}

type claudeRecoveryChunk struct {
	data []byte
	err  error
}

// This reader owns the original body and the single bounded read goroutine.
// Falling back to passthrough replays the exact held bytes, then drains this
// same reader; no prefetched data is lost and no second upstream read starts.
type claudeRecoveryBody struct {
	source  io.ReadCloser
	ctx     context.Context
	events  chan claudeRecoveryChunk
	done    chan struct{}
	exited  chan struct{}
	once    sync.Once
	prefix  *bytes.Reader
	pending []byte
	err     error
}

func newClaudeRecoveryBody(ctx context.Context, source io.ReadCloser) *claudeRecoveryBody {
	b := &claudeRecoveryBody{source: source, ctx: ctx, events: make(chan claudeRecoveryChunk), done: make(chan struct{}), exited: make(chan struct{})}
	go func() {
		defer close(b.exited)
		defer close(b.events)
		for {
			data := make([]byte, 16<<10)
			n, err := source.Read(data)
			if n > 0 || err != nil {
				select {
				case b.events <- claudeRecoveryChunk{data: data[:n], err: err}:
				case <-b.done:
					return
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
			select {
			case <-b.done:
				return
			case <-ctx.Done():
				return
			default:
			}
		}
	}()
	return b
}
func (b *claudeRecoveryBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.prefix != nil && b.prefix.Len() > 0 {
		return b.prefix.Read(p)
	}
	if len(b.pending) > 0 {
		n := copy(p, b.pending)
		b.pending = b.pending[n:]
		return n, nil
	}
	if b.err != nil {
		return 0, b.err
	}
	select {
	case chunk, ok := <-b.events:
		if !ok {
			return 0, io.EOF
		}
		b.pending, b.err = chunk.data, chunk.err
		if len(b.pending) > 0 {
			n := copy(p, b.pending)
			b.pending = b.pending[n:]
			return n, nil
		}
		return 0, b.err
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	case <-b.done:
		return 0, io.ErrClosedPipe
	}
}
func (b *claudeRecoveryBody) Close() error {
	var err error
	b.once.Do(func() { close(b.done); err = b.source.Close(); <-b.exited })
	return err
}

type claudeRecoveryStage struct {
	raw      []byte
	envelope claudeRecoveryEnvelope
	complete bool
	released bool
}

func stageClaudeRecovery(ctx context.Context, c *gin.Context, resp *http.Response, hold, heartbeat time.Duration, idle time.Duration) (stage claudeRecoveryStage, err error) {
	body := newClaudeRecoveryBody(ctx, resp.Body)
	resp.Body = body
	timer := time.NewTimer(hold)
	defer timer.Stop()
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	var idleTimer *time.Timer
	var idleCh <-chan time.Time
	if idle > 0 {
		idleTimer = time.NewTimer(idle)
		idleCh = idleTimer.C
		defer idleTimer.Stop()
	}
	var partial string
	var frame anthropicSSEFrameAssembler
	eligible := true
	feed := func(line string) {
		if !eligible {
			return
		}
		name, payload, ready, e := frame.line(strings.TrimSuffix(line, "\r"), claudeRecoveryLimit)
		if e != nil {
			eligible = false
			return
		}
		if ready {
			eligible = stage.envelope.observe(name, payload)
		}
	}
	release := func() { stage.released = true; body.prefix = bytes.NewReader(stage.raw) }
	for {
		if ctx.Err() != nil {
			_ = body.Close()
			return stage, ctx.Err()
		}
		select {
		case chunk, ok := <-body.events:
			if !ok {
				chunk.err = io.EOF
			}
			if idleTimer != nil && len(chunk.data) > 0 {
				if !idleTimer.Stop() {
					select {
					case <-idleTimer.C:
					default:
					}
				}
				idleTimer.Reset(idle)
			}
			stage.raw = append(stage.raw, chunk.data...)
			if len(stage.raw) > claudeRecoveryLimit {
				body.err = chunk.err
				release()
				return stage, nil
			}
			partial += string(chunk.data)
			for {
				at := strings.IndexByte(partial, '\n')
				if at < 0 {
					break
				}
				feed(partial[:at])
				partial = partial[at+1:]
				if !eligible {
					body.err = chunk.err
					release()
					return stage, nil
				}
			}
			if chunk.err != nil {
				if !errors.Is(chunk.err, io.EOF) {
					body.err = chunk.err
					release()
					return stage, nil
				}
				if partial != "" {
					feed(partial)
				}
				feed("")
				stage.complete = eligible && stage.envelope.start && stage.envelope.stop
				_ = body.Close()
				resp.Body = io.NopCloser(bytes.NewReader(stage.raw))
				return stage, nil
			}
		case <-idleCh:
			_ = body.Close()
			return stage, errAnthropicNativeStreamIdle
		case <-timer.C:
			release()
			return stage, nil
		case <-ticker.C:
			if ctx.Err() != nil {
				_ = body.Close()
				return stage, ctx.Err()
			}
			c.Header("Content-Type", "text/event-stream")
			c.Header("Cache-Control", "no-cache")
			c.Header("X-Accel-Buffering", "no")
			if _, err = io.WriteString(c.Writer, ": claude-tool-recovery\n\n"); err == nil {
				err = FlushGatewayResponse(c.Writer)
			}
			if err != nil {
				_ = body.Close()
				return stage, err
			}
		case <-ctx.Done():
			_ = body.Close()
			return stage, ctx.Err()
		}
	}
}

type claudeRecoveryResend func(context.Context) (*http.Response, error)

func recordClaudeRecoveryAttempt(c *gin.Context, account *Account, attempt int, reason string, usage ClaudeUsage) {
	// No tool text, arguments, URLs or credentials enter the diagnostic record.
	detail, _ := json.Marshal(map[string]any{"attempt": attempt, "input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens, "cache_read_input_tokens": usage.CacheReadInputTokens, "cache_creation_input_tokens": usage.CacheCreationInputTokens})
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{Platform: account.Platform, AccountID: account.ID, Kind: "tool_text_recovery", Reason: reason, Message: "Claude tool recovery: " + reason, Detail: string(detail)})
	logger.L().Info("anthropic.tool_recovery_attempt", zap.Int64("account_id", account.ID), zap.Int("attempt", attempt), zap.String("outcome", reason), zap.Int("input_tokens", usage.InputTokens), zap.Int("output_tokens", usage.OutputTokens), zap.Int("cache_read_tokens", usage.CacheReadInputTokens), zap.Int("cache_creation_tokens", usage.CacheCreationInputTokens))
}

// Preparation happens before either native SSE reader. Only comments may be
// delivered while holding. A retry never follows a real message/tool event,
// a hosted tool, refusal, transport failure, cap release or client write error.
func prepareClaudeToolRecovery(ctx context.Context, c *gin.Context, account *Account, wire []byte, resp *http.Response, resend claudeRecoveryResend, idle ...time.Duration) (*http.Response, *streamingResult, error) {
	return prepareClaudeToolRecoveryWithLimits(ctx, c, account, wire, resp, resend, claudeRecoveryHold, claudeRecoveryKeepalive, idle...)
}
func prepareClaudeToolRecoveryWithLimits(ctx context.Context, c *gin.Context, account *Account, wire []byte, resp *http.Response, resend claudeRecoveryResend, hold, heartbeat time.Duration, idle ...time.Duration) (*http.Response, *streamingResult, error) {
	policy := newClaudeRecoveryPolicy(account, wire)
	if policy == nil || c == nil || c.Request == nil || c.Writer.Written() || resp.StatusCode != http.StatusOK {
		return resp, nil, nil
	}
	// Retain both upstream and downstream cancellation even for a legacy detached
	// passthrough request. Cancellation during a buffered turn is not replayable.
	recoveryCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.Request.Context(), cancel)
	// A released body must keep a live context until its consumer closes it.
	retained := false
	defer func() {
		if !retained {
			stop()
			cancel()
		}
	}()
	var stage claudeRecoveryStage
	var idleInterval time.Duration
	if len(idle) > 0 {
		idleInterval = idle[0]
	}
	fail := func(cause error, disconnected bool) (*http.Response, *streamingResult, error) {
		_ = resp.Body.Close()
		kind, message := anthropicToolMarkupErrorType, anthropicToolMarkupErrorMessage
		if errors.Is(cause, errAnthropicNativeStreamIdle) {
			kind, message = "stream_timeout", "Upstream stream idle during tool recovery."
		}
		if disconnected {
			MarkOpsStreamError(c, "client_disconnected", "client disconnected during tool recovery", 499)
		} else {
			MarkOpsStreamFailure(c, kind, kind, message, http.StatusBadGateway)
		}
		if !disconnected && recoveryCtx.Err() == nil {
			c.Header("Content-Type", "text/event-stream")
			MarkResponseCommitted(c)
			e := writeClaudeRecoveryEvent(c.Writer, map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": message}})
			if e == nil {
				e = FlushGatewayResponse(c.Writer)
			}
			if e != nil {
				cause = errors.Join(cause, e)
				disconnected = true
			}
		}
		return resp, &streamingResult{usage: &stage.envelope.usage, clientDisconnect: disconnected}, cause
	}
	for attempt := 1; attempt <= 2; attempt++ {
		var err error
		stage, err = stageClaudeRecovery(recoveryCtx, c, resp, hold, heartbeat, idleInterval)
		if err != nil {
			recordClaudeRecoveryAttempt(c, account, attempt, "hold_failed", stage.envelope.usage)
			return fail(err, !errors.Is(err, errAnthropicNativeStreamIdle))
		}
		if stage.released {
			// The ordinary reader owns any remaining upstream bytes and errors.
			retained = true
			resp.Body = &claudeRecoveryCancelBody{ReadCloser: resp.Body, cancel: cancel, stop: stop}
			if attempt == 2 {
				recordClaudeRecoveryAttempt(c, account, attempt, "retry_released", stage.envelope.usage)
			}
			return resp, nil, nil
		}
		if !stage.complete {
			return resp, nil, nil
		}
		recovered, candidate, err := stage.envelope.recover(policy)
		if !candidate {
			// The complete response has been classified as ordinary prose.
			// Do not let the older prefix-only guard reinterpret an example.
			if stage.envelope.inputSeen && stage.envelope.outputSeen {
				c.Set(anthropicToolMarkupContextKey, map[string]bool(nil))
			}
			if attempt == 2 {
				recordClaudeRecoveryAttempt(c, account, attempt, "retry_completed", stage.envelope.usage)
			}
			return resp, nil, nil
		}
		if err == nil {
			recordClaudeRecoveryAttempt(c, account, attempt, "converted", stage.envelope.usage)
			_ = resp.Body.Close()
			resp.Body = io.NopCloser(bytes.NewReader(recovered))
			return resp, nil, nil
		}
		recordClaudeRecoveryAttempt(c, account, attempt, "invalid_text_call", stage.envelope.usage)
		if attempt == 2 || resend == nil || claudeToolRecoveryResent(c) {
			return fail(errClaudeRecoveryProtocol, false)
		}
		if recoveryCtx.Err() != nil {
			return fail(recoveryCtx.Err(), true)
		}
		_ = resp.Body.Close()
		c.Set(claudeToolRecoveryResentKey, true)
		next, sendErr, deliveryFailed := resendClaudeRecoveryWithKeepalive(recoveryCtx, c, resend, heartbeat, hold)
		if sendErr != nil || next == nil || next.Body == nil || next.StatusCode != http.StatusOK {
			if next != nil && next.Body != nil {
				_ = next.Body.Close()
			}
			recordClaudeRecoveryAttempt(c, account, 2, "resend_failed", ClaudeUsage{})
			return fail(errors.Join(errClaudeRecoveryProtocol, sendErr), deliveryFailed || recoveryCtx.Err() != nil)
		}
		c.Set("claude_tool_recovery_second_attempt", true)
		resp = next
	}
	return fail(errClaudeRecoveryProtocol, false)
}

type claudeRecoveryCancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
	stop   func() bool
}

func (b *claudeRecoveryCancelBody) Close() error { b.stop(); b.cancel(); return b.ReadCloser.Close() }

// Clone the accepted wire request; do not add the broken assistant message or
// replay prior tools. Header/body identity remains on the same chosen account.
func (s *GatewayService) resendClaudeRecovery(request *http.Request, account *Account, proxy string) claudeRecoveryResend {
	return func(ctx context.Context) (*http.Response, error) {
		if request == nil || request.GetBody == nil || !accountAllowedByAPIKeyGroup(ctx, account) {
			return nil, errClaudeRecoveryProtocol
		}
		if account.gatewayProtocolSource != nil {
			return nil, errClaudeRecoveryProtocol
		}
		if s.accountRepo != nil {
			latest, err := s.accountRepo.GetByID(ctx, account.ID)
			if err != nil || latest == nil || latest.Status != StatusActive || !latest.Schedulable || openAITurnRouteFingerprint(latest) != openAITurnRouteFingerprint(account) {
				return nil, errClaudeRecoveryProtocol
			}
		}
		retry := request.Clone(ctx)
		body, err := request.GetBody()
		if err != nil {
			return nil, err
		}
		retry.Body = body
		defer func() { _ = body.Close() }()
		response, err := s.httpUpstream.DoWithTLS(retry, proxy, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
		s.rateLimitService.observeQualityResponse(ctx, account, response, err)
		return response, err
	}
}

// The customer's usage continues to describe the final delivered attempt. The
// abandoned attempt is retained separately in Ops/journal; the platform bears
// that retry cost rather than silently charging the customer twice.
func recordClaudeRecoveryFinal(c *gin.Context, account *Account, result *streamingResult) {
	if c == nil || !c.GetBool("claude_tool_recovery_second_attempt") || result == nil || result.usage == nil {
		return
	}
	recordClaudeRecoveryAttempt(c, account, 2, "final_observed_usage", *result.usage)
}

// Keep transport comments alive during the one extra HTTP header wait too.
// Only this goroutine writes downstream; cancellation owns late responses.
func resendClaudeRecoveryWithKeepalive(ctx context.Context, c *gin.Context, resend claudeRecoveryResend, heartbeat, headerBudget time.Duration) (*http.Response, error, bool) {
	retryCtx, cancel := context.WithCancel(ctx)
	type outcome struct {
		response *http.Response
		err      error
	}
	result := make(chan outcome)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		resp, err := resend(retryCtx)
		select {
		case result <- outcome{resp, err}:
		case <-retryCtx.Done():
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
	}()
	retained := false
	defer func() {
		if !retained {
			cancel()
			<-exited
		}
	}()
	headerTimer := time.NewTimer(headerBudget)
	defer headerTimer.Stop()
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case out := <-result:
			if ctx.Err() != nil {
				if out.response != nil && out.response.Body != nil {
					_ = out.response.Body.Close()
				}
				return nil, ctx.Err(), true
			}
			if out.err != nil || out.response == nil || out.response.Body == nil {
				if out.response != nil && out.response.Body != nil {
					_ = out.response.Body.Close()
				}
				return nil, out.err, false
			}
			retained = true
			out.response.Body = &claudeRecoveryCancelBody{ReadCloser: out.response.Body, cancel: cancel, stop: func() bool { return true }}
			return out.response, out.err, false
		case <-headerTimer.C:
			return nil, context.DeadlineExceeded, false
		case <-ctx.Done():
			return nil, ctx.Err(), true
		case <-ticker.C:
			c.Header("Content-Type", "text/event-stream")
			c.Header("Cache-Control", "no-cache")
			c.Header("X-Accel-Buffering", "no")
			_, err := io.WriteString(c.Writer, ": claude-tool-recovery\n\n")
			if err == nil {
				err = FlushGatewayResponse(c.Writer)
			}
			if err != nil {
				return nil, err, true
			}
		}
	}
}
