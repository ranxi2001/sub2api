//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func failoverWindowFixture(t *testing.T, window time.Duration) (*APIKeyGroupFailover, *gin.Context) {
	t.Helper()
	state := NewAPIKeyGroupFailover()
	id := int64(1)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	require.True(t, state.Activate(key, []byte(`{"model":"fixture","input":"hello","stream":true}`), true))
	state.Select(key)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(WithAPIKeyGroupFailover(context.Background(), state))
	attempt, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(attempt)
	state.StartResponseWindow(c.Request.Context(), window)
	t.Cleanup(cancel)
	return state, c
}

func TestGroupFailoverPythonSDKHeaders(t *testing.T) {
	// Captured with AsyncOpenAI 3.76.1 responses.create(input="hello", stream=True).
	headers := http.Header{
		"Authorization": {"Bearer local-fixture"}, "Accept": {"application/json"},
		"Content-Type": {"application/json"}, "Accept-Encoding": {"gzip, deflate"},
		"Connection": {"keep-alive"}, "User-Agent": {"AsyncOpenAI/Python 3.76.1"},
		"X-Stainless-Lang": {"python"}, "X-Stainless-Package-Version": {"3.76.1"},
		"X-Stainless-Os": {"Windows"}, "X-Stainless-Arch": {"other:amd64"},
		"X-Stainless-Runtime": {"CPython"}, "X-Stainless-Runtime-Version": {"3.14.3"},
		"X-Stainless-Async": {"async:asyncio"}, "X-Stainless-Retry-Count": {"0"},
		"X-Stainless-Read-Timeout": {"600"},
	}
	require.True(t, SafeGroupFailoverHeaders(headers))
	require.False(t, SafeGroupFailoverHeaders(headers, true), "a forwarded client timeout changes execution semantics")
	headers.Del("X-Stainless-Read-Timeout")
	require.True(t, SafeGroupFailoverHeaders(headers, true))
	for _, name := range []string{"X-Stainless-Unknown", "X-Stainless-Timeout", "OpenAI-Project", "OpenAI-Beta", "Idempotency-Key", "Content-Encoding"} {
		t.Run(name, func(t *testing.T) {
			h := headers.Clone()
			h.Set(name, "fixture")
			require.False(t, SafeGroupFailoverHeaders(h))
		})
	}
}

func TestGroupFailoverWindowDoesNotReset(t *testing.T) {
	state, c := failoverWindowFixture(t, time.Minute)
	require.True(t, state.SuppressHeartbeat())
	deadline := state.window.deadline
	groupDeadline := state.window.groupDeadline
	state.StartResponseWindow(c.Request.Context(), time.Hour)
	require.Equal(t, deadline, state.window.deadline)
	require.Equal(t, groupDeadline, state.window.groupDeadline)

	state.observeUpstreamResult(c.Request.Context(), nil, io.EOF)
	require.True(t, state.ForwardFailure(c.Request.Context()))
	require.NotNil(t, state.Next(c.Request.Context()))
	id := int64(2)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: id, Platform: PlatformOpenAI}}
	require.True(t, state.Activate(key, []byte(`{"model":"fixture","input":"hello","stream":true}`), true))
	state.Select(key)
	state.StartResponseWindow(c.Request.Context(), time.Hour)
	require.Equal(t, deadline, state.window.deadline, "all groups share one absolute deadline")
	require.True(t, state.SuppressHeartbeat())

	state.mu.Lock()
	state.window.deadline = time.Now().Add(-time.Second)
	state.mu.Unlock()
	require.False(t, state.SuppressHeartbeat(), "normal heartbeats resume at expiry")
	state.observeUpstreamResult(c.Request.Context(), nil, io.EOF)
	require.False(t, state.ForwardFailure(c.Request.Context()), "expiry forbids another group")
}

func TestGroupFailoverAttemptTimeoutKeepsClientAlive(t *testing.T) {
	state, c := failoverWindowFixture(t, 100*time.Millisecond)
	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", strings.NewReader("{}"))
	req = req.WithContext(c.Request.Context())
	req, guard := guardGroupFailoverAttempt(req)
	require.NotNil(t, guard)
	httptrace.ContextClientTrace(req.Context()).WroteRequest(httptrace.WroteRequestInfo{})
	select {
	case <-req.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("group deadline did not cancel the child attempt")
	}
	_, err := guard.finish(nil, req.Context().Err())
	var timeout *apiKeyGroupAttemptTimeout
	require.ErrorAs(t, err, &timeout)
	require.NoError(t, c.Request.Context().Err(), "client context must survive for the next group")
	state.observeUpstreamResult(req.Context(), nil, err)
	failure := groupFailoverTimeoutError(c, err)
	require.NotNil(t, failure)
	require.True(t, failure.HeaderTimeoutSubmitted)
	require.True(t, state.ForwardFailure(c.Request.Context()))
}

func TestGroupFailoverCommitAndLastGroupDoNotCancelUpstream(t *testing.T) {
	for _, terminal := range []string{"output", "policy", "last_group", "expired"} {
		t.Run(terminal, func(t *testing.T) {
			state, c := failoverWindowFixture(t, time.Minute)
			switch terminal {
			case "output":
				state.OutputStarted()
			case "policy":
				state.Close()
			case "last_group":
				state.mu.Lock()
				state.visited[1] = true
				state.groupID = 2
				state.mu.Unlock()
				state.StartResponseWindow(c.Request.Context(), time.Minute)
			case "expired":
				state.mu.Lock()
				state.window.deadline = time.Now().Add(-time.Second)
				state.mu.Unlock()
			}
			req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil).WithContext(c.Request.Context())
			_, guard := guardGroupFailoverAttempt(req)
			require.Nil(t, guard)
			require.NoError(t, req.Context().Err())
		})
	}
}

func TestGroupFailoverSilentStreamRetainsUsageAndOutputStops(t *testing.T) {
	for _, blocked := range []string{"", "usage", "semantic", "output", "canceled"} {
		t.Run(blocked, func(t *testing.T) {
			state, c := failoverWindowFixture(t, time.Minute)
			var usage OpenAIUsage
			if blocked == "usage" {
				usage.CacheReadInputTokens = 1
			}
			if blocked == "output" {
				state.OutputStarted()
			}
			if blocked == "canceled" {
				ctx, cancel := context.WithCancel(c.Request.Context())
				cancel()
				c.Request = c.Request.WithContext(ctx)
			}
			err := groupFailoverSilentStreamError(c, errOpenAISSEIdle, &usage, blocked == "semantic")
			if blocked == "" {
				require.NotNil(t, err)
				require.True(t, err.HeaderTimeoutSubmitted, "a sent but silent stream may have incurred cost")
			} else {
				require.Nil(t, err)
			}
		})
	}
	_, c := failoverWindowFixture(t, time.Minute)
	require.Nil(t, groupFailoverSilentStreamError(c, errors.New("unclassified local failure"), nil, false))
}
