package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Bound silence across all groups, including their existing account retries.
const APIKeyGroupFailoverResponseWindow = 30 * time.Second

type apiKeyGroupResponseWindow struct {
	deadline, groupDeadline time.Time
	minSlice                time.Duration
	group                   int64
	parent                  context.Context
	stop                    chan struct{}
	once                    sync.Once
}

func (w *apiKeyGroupResponseWindow) close() {
	if w != nil {
		w.once.Do(func() { close(w.stop) })
	}
}

func WithAPIKeyGroupFailover(ctx context.Context, state *APIKeyGroupFailover) context.Context {
	if state != nil {
		state.mu.Lock()
		if state.parent == nil {
			state.parent = ctx
		}
		state.mu.Unlock()
	}
	return context.WithValue(ctx, apiKeyGroupFailoverContextKey{}, state)
}

// StartResponseWindow runs only after the selected group and body qualify. A
// fresh Gin context must not reset the request-wide deadline or account budget.
func (s *APIKeyGroupFailover) StartResponseWindow(ctx context.Context, limit time.Duration) {
	if s == nil || ctx == nil || limit <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || s.closed || s.output || s.groupID == 0 || !gjson.GetBytes(s.body, "stream").Bool() {
		return
	}
	if s.window == nil {
		parent := s.parent
		if parent == nil {
			parent = ctx
		}
		deadline := time.Now().Add(limit)
		if parentDeadline, ok := parent.Deadline(); ok && parentDeadline.Before(deadline) {
			deadline = parentDeadline
		}
		s.window = &apiKeyGroupResponseWindow{deadline: deadline, minSlice: limit / 6, parent: parent, stop: make(chan struct{})}
	}
	w := s.window
	if w.group == s.groupID {
		return
	}
	w.group = s.groupID
	w.groupDeadline = time.Time{}
	if s.hasAlternativeLocked() {
		// Split silence only when both groups get a meaningful slice (5 s
		// each in the usual 30 s window). Never synthesize a succession of
		// sub-second, potentially billable timeouts. Explicit failures can
		// still switch groups until the shared deadline, without a count cap.
		now := time.Now()
		if slice := w.deadline.Sub(now) / 2; slice >= w.minSlice && slice > 0 {
			w.groupDeadline = now.Add(slice)
		}
	}
}

func (s *APIKeyGroupFailover) windowOpenLocked() bool {
	return s.active && !s.closed && !s.output && s.window != nil && !s.progress && s.window.parent.Err() == nil && time.Now().Before(s.window.deadline)
}

// SuppressHeartbeat is checked at the emission site, before headers, stream
// flags or accounting change. At expiry the original heartbeat path resumes.
func (s *APIKeyGroupFailover) SuppressHeartbeat() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.windowOpenLocked()
}

// BeginHeartbeat reserves commitment before any wire write. The deadline and
// failure certificate use the same lock, so a beat cannot race a group replay.
func (s *APIKeyGroupFailover) BeginHeartbeat() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.windowOpenLocked() {
		return false
	}
	s.output = true
	s.window.close()
	return true
}

func (s *APIKeyGroupFailover) GroupRetryDue() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.windowOpenLocked() && !s.window.groupDeadline.IsZero() && !time.Now().Before(s.window.groupDeadline)
}

func (s *APIKeyGroupFailover) hasResponseWindow() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.window != nil
}

// Upstream usage/output cannot be replayed even while it is staged locally.
func (s *APIKeyGroupFailover) observeProgress(usage *OpenAIUsage, semantic bool) {
	if s == nil || (!semantic && !mediaStreamHasUsage(usage)) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Buffered requests have no stream window. They still must not replay
	// partial results, but successful responses may publish affinity.
	s.progress = true
	s.window.close()
}

// GroupQueueDeadline limits account-capacity waits before any upstream send.
func (s *APIKeyGroupFailover) GroupQueueDeadline() (time.Time, bool) {
	if s == nil {
		return time.Time{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.windowOpenLocked() || s.window.groupDeadline.IsZero() {
		return time.Time{}, false
	}
	return s.window.groupDeadline, true
}

// A group deadline is not a cancellation of the inbound request. Preserve a
// typed cause and whether the upstream may already have received the request.
type apiKeyGroupAttemptTimeout struct{ submitted bool }

func (*apiKeyGroupAttemptTimeout) Error() string { return "OpenAI group response window elapsed" }
func (*apiKeyGroupAttemptTimeout) Unwrap() error { return context.DeadlineExceeded }

type apiKeyGroupAttemptContextKey struct{}

type apiKeyGroupAttemptGuard struct {
	ctx       context.Context
	cancel    context.CancelCauseFunc
	stop      chan struct{}
	done      chan struct{}
	once      sync.Once
	submitted atomic.Bool
}

// Install at the native transport boundary, after upstream context detachment.
// Disabling/committing failover stops the timer without canceling a healthy body.
func guardGroupFailoverAttempt(req *http.Request) (*http.Request, *apiKeyGroupAttemptGuard) {
	s := APIKeyGroupFailoverFromContext(req.Context())
	if s == nil {
		return req, nil
	}
	s.mu.Lock()
	if !s.windowOpenLocked() || s.window.groupDeadline.IsZero() {
		s.mu.Unlock()
		return req, nil
	}
	w, deadline := s.window, s.window.groupDeadline
	ctx, cancel := context.WithCancelCause(req.Context())
	ctx = context.WithValue(ctx, apiKeyGroupAttemptContextKey{}, true)
	g := &apiKeyGroupAttemptGuard{ctx: ctx, cancel: cancel, stop: make(chan struct{}), done: make(chan struct{})}
	trace := &httptrace.ClientTrace{
		WroteHeaders: func() { g.submitted.Store(true) },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				g.submitted.Store(true)
			}
		},
	}
	if !time.Now().Before(deadline) {
		g.cancel(&apiKeyGroupAttemptTimeout{})
	}
	s.mu.Unlock()
	go func() {
		defer close(g.done)
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-g.stop:
		case <-w.stop:
		case <-ctx.Done():
		case <-w.parent.Done():
			s.mu.Lock()
			if !s.closed && !s.output && !s.progress {
				g.cancel(context.Cause(w.parent))
			}
			s.mu.Unlock()
		case <-timer.C:
			// Serialize timeout with commitment and policy invalidation.
			s.mu.Lock()
			if s.windowOpenLocked() && s.window == w {
				g.cancel(&apiKeyGroupAttemptTimeout{submitted: g.submitted.Load()})
			}
			s.mu.Unlock()
		}
	}()
	return req.Clone(httptrace.WithClientTrace(ctx, trace)), g
}

func (g *apiKeyGroupAttemptGuard) close() {
	if g != nil {
		g.once.Do(func() { close(g.stop); <-g.done; g.cancel(context.Canceled) })
	}
}

func (g *apiKeyGroupAttemptGuard) finish(resp *http.Response, err error) (*http.Response, error) {
	if g == nil {
		return resp, err
	}
	var timeout *apiKeyGroupAttemptTimeout
	if errors.As(context.Cause(g.ctx), &timeout) {
		g.close()
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, timeout
	}
	if err != nil || resp == nil || resp.Body == nil {
		g.close()
		return resp, err
	}
	g.submitted.Store(true)
	resp.Body = &apiKeyGroupAttemptBody{ReadCloser: resp.Body, guard: g}
	return resp, nil
}

type apiKeyGroupAttemptBody struct {
	io.ReadCloser
	guard *apiKeyGroupAttemptGuard
}

func (b *apiKeyGroupAttemptBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		var timeout *apiKeyGroupAttemptTimeout
		if errors.As(context.Cause(b.guard.ctx), &timeout) {
			return n, timeout
		}
	}
	return n, err
}
func (b *apiKeyGroupAttemptBody) Close() error {
	b.guard.close()
	return b.ReadCloser.Close()
}

func groupFailoverTimeoutError(c *gin.Context, err error) *UpstreamFailoverError {
	var timeout *apiKeyGroupAttemptTimeout
	if c == nil || c.Request == nil || c.Request.Context().Err() != nil || !errors.As(err, &timeout) || !APIKeyGroupFailoverFromContext(c.Request.Context()).SuppressHeartbeat() {
		return nil
	}
	return &UpstreamFailoverError{
		StatusCode: http.StatusGatewayTimeout, ResponseBody: []byte(timeout.Error()),
		Stage: GatewayFailureStageInference, Scope: GatewayFailureScopeRequest,
		NextAccountAction: NextAccountRetry, HeaderTimeoutSubmitted: timeout.submitted,
		ClientStatusCode: http.StatusGatewayTimeout, ClientMessage: timeout.Error(),
	}
}

// Silence is retryable only for an opted-in pure-text request with no observed
// output/usage. Reuse the header-timeout surcharge for possible upstream cost.
func groupFailoverSilentStreamError(c *gin.Context, err error, usage *OpenAIUsage, semantic bool) *UpstreamFailoverError {
	if c == nil || c.Request == nil || c.Request.Context().Err() != nil || semantic || mediaStreamHasUsage(usage) || !APIKeyGroupFailoverFromContext(c.Request.Context()).SuppressHeartbeat() {
		return nil
	}
	if failure := groupFailoverTimeoutError(c, err); failure != nil {
		return failure
	}
	if !errors.Is(err, errOpenAISSEIdle) && !errors.Is(err, errOpenAISSEFirstOutput) {
		return nil
	}
	return &UpstreamFailoverError{
		StatusCode: http.StatusGatewayTimeout, ResponseBody: []byte("OpenAI upstream stream timed out before output"),
		Stage: GatewayFailureStageInference, Scope: GatewayFailureScopeRequest,
		NextAccountAction: NextAccountRetry, HeaderTimeoutSubmitted: true,
	}
}
