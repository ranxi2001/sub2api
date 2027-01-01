package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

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

// Only an actual failure can move the request. While another group is still
// possible, a heartbeat would commit the response and prevent that recovery.
func (s *APIKeyGroupFailover) suppressHeartbeatLocked() bool {
	return s.streaming && s.replayableLocked() && s.hasAlternativeLocked()
}

func (s *APIKeyGroupFailover) SuppressHeartbeat() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.suppressHeartbeatLocked()
}

// Reserve commitment before writing. Replaying and sending a heartbeat must
// never both win, even when a failure races the heartbeat ticker.
func (s *APIKeyGroupFailover) BeginHeartbeat() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.suppressHeartbeatLocked() {
		return false
	}
	s.output = true
	return true
}

// Usage on error must still settle after progress, commitment or closure.
func (s *APIKeyGroupFailover) groupStream() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streaming && s.groupID != 0
}

func (s *APIKeyGroupFailover) observeProgress(usage *OpenAIUsage, semantic bool) {
	if s == nil || (!semantic && !mediaStreamHasUsage(usage)) {
		return
	}
	s.mu.Lock()
	s.progress = true
	s.mu.Unlock()
}

type apiKeyGroupAttemptGuard struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	stop   func() bool
}

// Native streaming transports detach to drain usage after a disconnect. Until
// progress, propagate the original client's cancellation without imposing a
// group deadline. A client who already left must not trigger another send.
func guardGroupFailoverAttempt(req *http.Request) (*http.Request, *apiKeyGroupAttemptGuard) {
	s := APIKeyGroupFailoverFromContext(req.Context())
	if s == nil {
		return req, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	parent := s.parent
	if parent == nil || !s.streaming || !s.active || s.closed || s.output || s.progress || s.groupID == 0 || !s.hasAlternativeLocked() {
		return req, nil
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	stop := context.AfterFunc(parent, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed && !s.output && !s.progress {
			cancel(context.Cause(parent))
		}
	})
	if parent.Err() != nil {
		cancel(context.Cause(parent))
	}
	return req.Clone(ctx), &apiKeyGroupAttemptGuard{ctx, cancel, stop}
}

func (g *apiKeyGroupAttemptGuard) close() {
	if g != nil {
		g.stop()
		g.cancel(context.Canceled)
	}
}

func (g *apiKeyGroupAttemptGuard) finish(resp *http.Response, err error) (*http.Response, error) {
	if g == nil {
		return resp, err
	}
	if err != nil || resp == nil || resp.Body == nil {
		g.close()
		return resp, err
	}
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
		if timeout, ok := context.Cause(b.guard.ctx).(*firstOutputTimeoutError); ok {
			return n, timeout
		}
	}
	return n, err
}

func (b *apiKeyGroupAttemptBody) Close() error {
	b.guard.close()
	return b.ReadCloser.Close()
}

// Keep the site's RequestFailover timeout, including its existing effort and
// switch budgets. Unlike the ordinary read-ahead path, give the protocol reader
// the response immediately so it can observe partial usage before the timeout.
func (s *APIKeyGroupFailover) sendUntilProgress(req *http.Request, request failoverRequest, limit time.Duration, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	timeout := &firstOutputTimeoutError{limit: limit, model: request.model}
	// canMoveOn only knows about accounts in this group. Returning SSE
	// headers closes its same-account retry, not our other authorized group.
	var settled bool
	timer := time.AfterFunc(limit, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !settled && s.suppressHeartbeatLocked() {
			cancel(timeout)
		}
	})
	guard := &apiKeyGroupAttemptGuard{ctx, cancel, timer.Stop}
	resp, err := send(req.Clone(ctx))
	if err != nil || resp == nil || resp.Body == nil || resp.StatusCode >= http.StatusBadRequest || !isEventStreamResponse(resp.Header) {
		s.mu.Lock()
		settled = true
		s.mu.Unlock()
		timer.Stop()
	}
	if context.Cause(ctx) == timeout {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return guard.finish(nil, timeout)
	}
	return guard.finish(resp, err)
}

// A configured stream timeout can only replay before any semantic output or
// usage. Preserve the existing charge for a submitted idle/first-output retry.
func groupFailoverSilentStreamError(c *gin.Context, err error, usage *OpenAIUsage, semantic bool) *UpstreamFailoverError {
	if c == nil || c.Request == nil || c.Request.Context().Err() != nil || semantic || mediaStreamHasUsage(usage) || !APIKeyGroupFailoverFromContext(c.Request.Context()).SuppressHeartbeat() {
		return nil
	}
	var timeout *firstOutputTimeoutError
	if errors.As(err, &timeout) {
		return &UpstreamFailoverError{StatusCode: http.StatusGatewayTimeout, Reason: FirstOutputTimeoutReason, ResponseBody: []byte(timeout.Error())}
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
