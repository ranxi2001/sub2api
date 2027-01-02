//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// failoverWindowFixture activates a streaming request with an alternative
// group. Activation records stream:true; no group timer is ever armed.
func failoverWindowFixture(t *testing.T) (*APIKeyGroupFailover, *gin.Context, context.CancelFunc) {
	t.Helper()
	state := NewAPIKeyGroupFailover()
	id := int64(1)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	require.True(t, state.Activate(key, []byte(`{"model":"fixture","input":"hello","stream":true}`), true))
	state.Select(key)
	parent, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(WithAPIKeyGroupFailover(parent, state))
	return state, c, cancel
}

// A fresh handler must not grant the logical request another batch of site
// timeouts. Other failures can still move the request after this limit.
func TestGroupFailoverFirstOutputSwitchBudgetSurvivesFreshGin(t *testing.T) {
	group := NewAPIKeyGroupFailover()
	defer group.Close()
	root := WithAPIKeyGroupFailover(t.Context(), group)
	settings := &SettingService{settingRepo: &failoverSettingRepoStub{value: `{"enabled":true,"max_timeout_switches":2}`}}
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupIDs: []int64{1, 2, 3, 4, 5, 6}}
	body := []byte(`{"model":"fixture","input":"hello","stream":true}`)
	for i, id := range key.GroupIDs {
		key.GroupID, key.Group = &id, &Group{ID: id, Platform: PlatformOpenAI}
		require.True(t, group.ActivateForPath(root, key, body, true, "/v1/responses"))
		group.Select(key)
		if i == 4 { // preselection found an empty group before the scheduler started
			require.True(t, group.CapacityMiss(root))
			require.Equal(t, body, group.Next(root))
			continue
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequestWithContext(root, http.MethodPost, "/v1/responses", nil)
		startRequestFailover(c, settings, RequestFailoverOptions{MaxSwitches: 3})
		ctx := c.Request.Context()
		flow := RequestFailoverFromContext(ctx)
		require.NotNil(t, flow)
		pool := &failoverPool{accounts: []Account{*relayTestAccount(id, "https://relay.example")}}
		selection, _, err := flow.choose(ctx, pool.choice(nil))
		require.NoError(t, err)
		selection.ReleaseFunc()
		limit := flow.firstOutputLimit(ctx, flow.currentTurn(), failoverRequest{stream: true})
		if i < 3 {
			require.Equal(t, 30*time.Second, limit, "502 does not consume a silence switch")
		} else {
			require.Zero(t, limit, "group %d must not restart the site's timer after two timeout switches", id)
		}
		if i == len(key.GroupIDs)-1 {
			break
		}
		failure := upstreamFailure(http.StatusBadGateway)
		if i == 0 || i == 2 {
			failure.StatusCode, failure.Reason = http.StatusGatewayTimeout, FirstOutputTimeoutReason
		}
		flow.RecordFailure(id, failure, false)
		group.beginUpstreamAttempt()
		group.observeUpstreamResult(ctx, &http.Response{StatusCode: failure.StatusCode}, nil)
		require.True(t, group.ForwardFailure(ctx))
		require.Equal(t, body, group.Next(root))
	}
	require.Zero(t, group.HeaderTimeoutRetries())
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

// Parent cancellation is the only way the guard ends an attempt. It reaches
// the upstream and the Gin attempt context stays usable. There is no group
// timer, so the cause is the client's own cancellation and never a timeout.
// A parent that already left forbids submission.
func TestGroupFailoverParentCancelReachesAttempt(t *testing.T) {
	for _, pre := range []string{"running", "canceled"} {
		t.Run(pre, func(t *testing.T) {
			state, c, cancel := failoverWindowFixture(t)
			if pre == "canceled" {
				cancel()
			}
			req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", strings.NewReader("{}"))
			req = req.WithContext(c.Request.Context())
			req, guard := guardGroupFailoverAttempt(req)
			require.NotNil(t, guard, "an opted-in streaming attempt is guarded")
			t.Cleanup(guard.close)
			if pre == "running" {
				require.NoError(t, req.Context().Err())
				time.Sleep(1500 * time.Millisecond)
				require.NoError(t, req.Context().Err(), "no group timer may cut a silent attempt")
				cancel()
			}
			select {
			case <-req.Context().Done():
			case <-time.After(time.Second):
				t.Fatal("parent cancellation did not reach the child attempt")
			}
			_, err := guard.finish(nil, req.Context().Err())
			require.ErrorIs(t, err, context.Canceled, "a client cancel is never rewritten into a timeout")
			state.observeUpstreamResult(req.Context(), nil, err)
			require.False(t, state.ForwardFailure(c.Request.Context()), "a canceled request cannot replay")
		})
	}
}

func TestGroupFailoverCommitAndLastGroupKeepNormalHeartbeat(t *testing.T) {
	for _, terminal := range []string{"output", "policy", "last_group", "no_alternative_probe"} {
		t.Run(terminal, func(t *testing.T) {
			state, c, _ := failoverWindowFixture(t)
			require.True(t, state.SuppressHeartbeat(), "alternatives postpone the heartbeat")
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
			case "no_alternative_probe":
				// A real probe found no other routable group: this group keeps
				// its account retries and its normal heartbeat.
				state.checkAlternatives(c.Request.Context(), multiGroupRouterStub{2: {Available: false}}, []apiKeyGroupCandidate{
					{key: &APIKey{Group: &Group{ID: 1, Platform: PlatformOpenAI}}, probed: true, availability: APIKeyGroupAvailability{Available: true}},
					{key: &APIKey{Group: &Group{ID: 2, Platform: PlatformOpenAI}}},
				}, 1, "fixture")
			}
			require.False(t, state.HasAlternative(), "no replay is licensed")
			require.False(t, state.SuppressHeartbeat(), "the original heartbeat path resumes")
			req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil).WithContext(c.Request.Context())
			_, guard := guardGroupFailoverAttempt(req)
			require.Nil(t, guard, "without an alternative the attempt is not guarded")
			require.NoError(t, req.Context().Err())
		})
	}
}

func TestGroupFailoverSilentStreamRetainsUsageAndOutputStops(t *testing.T) {
	for _, blocked := range []string{"", "usage", "semantic", "output", "canceled", "no_alternative"} {
		t.Run(blocked, func(t *testing.T) {
			state, c, cancel := failoverWindowFixture(t)
			var usage OpenAIUsage
			if blocked == "usage" {
				usage.CacheReadInputTokens = 1
			}
			if blocked == "output" {
				state.OutputStarted()
			}
			if blocked == "no_alternative" {
				state.mu.Lock()
				state.visited[1] = true
				state.groupID = 2
				state.mu.Unlock()
			}
			if blocked == "canceled" {
				cancel()
			}
			err := groupFailoverSilentStreamError(c, errOpenAISSEIdle, &usage, blocked == "semantic")
			if blocked == "" {
				require.NotNil(t, err, "a configured idle timeout is a real failure and may move groups")
				require.True(t, err.HeaderTimeoutSubmitted, "a sent but silent stream may have incurred cost")
			} else {
				require.Nil(t, err)
			}
		})
	}
	_, c, _ := failoverWindowFixture(t)
	require.Nil(t, groupFailoverSilentStreamError(c, errors.New("unclassified local failure"), nil, false))
}
