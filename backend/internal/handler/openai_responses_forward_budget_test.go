//go:build unit

package handler

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResponsesForwardBudgetBoundaries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	require.Nil(t, newResponsesForwardBudget(nil))
	require.Nil(t, newResponsesForwardBudget(cfg))
	cfg.Gateway.ResponsesForwardMemoryBudgetBytes = 96 << 20
	h := &OpenAIGatewayHandler{responsesForwardBudget: newResponsesForwardBudget(cfg)}
	c, _ := newOpenAIResponsesFailoverTestContext(t, t.Context())
	first, ok := h.admitResponsesForward(c, 16<<20)
	require.True(t, ok)
	defer first()
	second, ok := h.admitResponsesForward(c, 8<<20)
	require.True(t, ok)
	defer second()
	small, ok := h.admitResponsesForward(c, (8<<20)-1)
	require.True(t, ok)
	require.Nil(t, small)

	stream, rec := newOpenAIResponsesFailoverTestContext(t, t.Context())
	stream.Writer.Header().Set("Content-Type", "text/event-stream")
	_, err := stream.Writer.WriteString(": keepalive\n\n")
	require.NoError(t, err)
	_, ok = h.admitResponsesForward(stream, 8<<20)
	require.False(t, ok)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Empty(t, rec.Header().Get("Retry-After"))
	require.Contains(t, rec.Body.String(), "response.failed")
	require.Contains(t, rec.Body.String(), "responses_forward_busy")
}

func TestResponsesForwardBudgetConcurrent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Gateway.ResponsesForwardMemoryBudgetBytes = 64 << 20
	h := &OpenAIGatewayHandler{responsesForwardBudget: newResponsesForwardBudget(cfg)}
	const clients = 12
	start := make(chan struct{})
	results := make(chan func(), clients)
	for range clients {
		c, _ := newOpenAIResponsesFailoverTestContext(t, t.Context())
		go func() {
			<-start
			release, _ := h.admitResponsesForward(c, 8<<20)
			results <- release
		}()
	}
	close(start)
	var releases []func()
	for range clients {
		if release := <-results; release != nil {
			releases = append(releases, release)
		}
	}
	require.Len(t, releases, 2)
	for _, release := range releases {
		release()
	}
	c, _ := newOpenAIResponsesFailoverTestContext(t, t.Context())
	release, ok := h.admitResponsesForward(c, 16<<20)
	require.True(t, ok)
	release()
}

func TestResponsesForwardBudgetHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	entered, unblock := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(unblock) })
	defer resume()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	upstream := &openAIResponsesFailoverCancelUpstream{onFirstDo: func() {
		close(entered)
		<-unblock
	}}
	h := newOpenAIResponsesFailoverTestHandler(t, upstream)
	h.cfg.Gateway.ResponsesForwardMemoryBudgetBytes = 32 << 20
	h.responsesForwardBudget = newResponsesForwardBudget(h.cfg)
	const size = 8 << 20
	makeRequest := func(ctx context.Context, n int) (*gin.Context, func(int, string, string)) {
		// Use the long-context fixture so the separate token cap does not
		// reject this synthetic image before it can reach the mock upstream.
		c, rec := newIssue715Context(t, responsesForwardBody(n))
		c.Request = c.Request.WithContext(ctx)
		return c, func(status int, code, retry string) {
			t.Helper()
			require.Equal(t, status, rec.Code)
			require.Equal(t, code, gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
			require.Equal(t, retry, rec.Header().Get("Retry-After"))
		}
	}
	first, _ := makeRequest(ctx, size)
	done := make(chan struct{})
	go func() { defer close(done); h.Responses(first) }()
	select {
	case <-entered:
	case <-done:
		t.Fatal("first request never reached upstream")
	case <-time.After(30 * time.Second):
		t.Fatal("upstream not entered")
	}
	busy, checkBusy := makeRequest(t.Context(), size)
	h.Responses(busy)
	checkBusy(http.StatusServiceUnavailable, "responses_forward_busy", "1")
	large, checkLarge := makeRequest(t.Context(), size+1)
	h.Responses(large)
	checkLarge(http.StatusRequestEntityTooLarge, "responses_forward_too_large", "")
	require.Equal(t, "false", large.Writer.Header().Get("X-Should-Retry"))
	require.Len(t, upstream.calls(), 1)
	cancel()
	resume()
	<-done
	require.Len(t, upstream.calls(), 1)
	release, ok := h.admitResponsesForward(busy, size)
	require.True(t, ok, "handler must refund the full reservation on cancellation")
	release()
}

func responsesForwardBody(n int) string {
	const prefix = `{"model":"gpt-5.1","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,`
	const suffix = `"}]}]}`
	return prefix + strings.Repeat("A", n-len(prefix)-len(suffix)) + suffix
}

func TestResponsesForwardBudgetFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := newAstraProCapturedUpstream(astra403(), astra200())
	h := newOpenAIResponsesFailoverTestHandler(t, upstream, issue715AccountsOfType(service.AccountTypeAPIKey)...)
	h.cfg.Gateway.ResponsesForwardMemoryBudgetBytes = 32 << 20
	h.responsesForwardBudget = newResponsesForwardBudget(h.cfg)
	c, rec := newIssue715Context(t, responsesForwardBody(8<<20))
	h.Responses(c)
	require.Equal(t, http.StatusOK, rec.Code)
	_, ids, _ := upstream.snapshot()
	require.ElementsMatch(t, []int64{1, 2}, ids)
	release, ok := h.admitResponsesForward(c, 8<<20)
	require.True(t, ok)
	release()
}
