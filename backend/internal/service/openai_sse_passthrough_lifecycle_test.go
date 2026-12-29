package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requesttiming"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Only the test transport rewrites the target to a loopback server; request
// construction and detached-context handling use the real Forward path.
type sseLifecycleLoopbackUpstream struct {
	HTTPUpstream
	client *http.Client
	target *url.URL
}

func (u *sseLifecycleLoopbackUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	clone := req.Clone(req.Context())
	target := *u.target
	clone.URL, clone.Host, clone.RequestURI = &target, target.Host, ""
	return u.client.Do(clone)
}

func TestOpenAISSEReadPumpFullForwardSilence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"one partial output\",\"usage\":{\"input_tokens\":4,\"output_tokens\":2}}\n\n")
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Errorf("upstream test writer does not support http.Flusher")
			return
		}
		flusher.Flush()
		close(entered)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer unblock()
	target, err := url.Parse(server.URL)
	require.NoError(t, err)
	svc := &OpenAIGatewayService{
		cfg:          &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1}},
		httpUpstream: &sseLifecycleLoopbackUpstream{client: server.Client(), target: target},
	}
	a := ticketTestAccount(732)
	a.Extra = map[string]any{"openai_passthrough": true}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
	type outcome struct {
		result *OpenAIForwardResult
		err    error
	}
	collector := requesttiming.New(time.Now(), -1)
	done := make(chan outcome, 1)
	go func() {
		result, err := svc.Forward(requesttiming.With(context.Background(), collector), c, a, []byte(`{"model":"gpt-5.5","stream":true,"input":"synthetic","instructions":"synthetic"}`))
		done <- outcome{result, err}
	}()
	select {
	case <-entered:
	case got := <-done:
		t.Fatalf("upstream not entered: %v", got.err)
	case <-time.After(3 * time.Second):
		unblock()
		t.Fatal("upstream not entered within test bound")
	}
	select {
	case got := <-done:
		require.ErrorIs(t, got.err, errOpenAISSEIdle)
		require.NotNil(t, got.result, "observed partial usage must survive local timeout")
		require.Equal(t, 4, got.result.Usage.InputTokens)
		require.Equal(t, 2, got.result.Usage.OutputTokens)
		require.False(t, got.result.SucceededForScheduling())
		require.Empty(t, got.result.UpstreamTerminalEvent, "local timeout is not an upstream terminal")
		require.Contains(t, recorder.Body.String(), "response.failed")
		require.NotContains(t, recorder.Body.String(), "response.completed")
		require.True(t, IsResponseCommitted(c), "local timeout terminal must be visible to the handler")
		require.Nil(t, a.TempUnschedulableUntil)
		collector.Finish(200, false)
		collector.WhenFinished(func(data requesttiming.Snapshot) {
			require.Equal(t, "failed", data.Outcome)
			require.Contains(t, data.Events, "first_visible")
			require.Len(t, data.Attempts, 1)
			require.Contains(t, data.Attempts[0].Events, "first_visible")
			require.Empty(t, data.Terminal, "local timeout must not invent upstream completion")
		})
	case <-time.After(3 * time.Second):
		unblock()
		<-done
		t.Fatal("silent stream exceeded configured interval")
	}
}

func TestOpenAIPassthroughStreamDataIntervalUsesImageTimeout(t *testing.T) {
	svc := &OpenAIGatewayService{
		cfg: &config.Config{Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout:      180,
			ImageStreamDataIntervalTimeout: 900,
		}},
	}

	require.Equal(t, 180*time.Second, svc.openAIPassthroughStreamDataInterval(""))
	require.Equal(t, 900*time.Second, svc.openAIPassthroughStreamDataInterval("gpt-image-1"))
}

// Exercise the read pump's own idle timer, not a synthetic transport error.
type idlePassthroughUpstream struct {
	HTTPUpstream
	sends int
}

func (u *idlePassthroughUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.sends++
	return &http.Response{
		StatusCode: http.StatusOK, Request: req,
		Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body:   newOpenAICompatBlockingReadCloser([]byte("data: {\"type\":\"response.created\"}\n\n")),
	}, nil
}

func TestOpenAIPassthroughIdleBackoffNextRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		primary := Account{
			ID: 11, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Priority: 1,
			Status: StatusActive, Schedulable: true, Concurrency: 1,
			Extra:       map[string]any{"openai_passthrough": true},
			Credentials: map[string]any{"api_key": "fixture", "pool_mode": true},
		}
		other := primary
		other.ID, other.Priority = 12, 2
		upstream := &idlePassthroughUpstream{}
		svc := &OpenAIGatewayService{
			cfg:          &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 90, StreamKeepaliveInterval: 10}},
			httpUpstream: upstream,
			accountRepo:  schedulerTestOpenAIAccountRepo{accounts: []Account{primary, other}},
			cache:        &schedulerTestGatewayCache{},
		}
		ctx := context.Background()
		const model = "gpt-5.5"
		pick := func(model string) int64 {
			t.Helper()
			a, err := svc.SelectAccountForModel(ctx, nil, "", model)
			require.NoError(t, err)
			return a.ID
		}
		stall := func(attempt int) {
			t.Helper()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			body := []byte(`{"model":"gpt-5.5","stream":true,"input":[
				{"type":"function_call","name":"demo","call_id":"f","arguments":"{}"},
				{"type":"function_call_output","call_id":"f","output":"done"}]}`)
			result, err := svc.Forward(ctx, c, &primary, body)
			require.ErrorIs(t, err, errOpenAISSEIdle)
			var replay *UpstreamFailoverError
			require.False(t, errors.As(err, &replay))
			require.Nil(t, result)
			require.Equal(t, attempt, upstream.sends)
			require.True(t, IsResponseCommitted(c))
			require.Equal(t, 1, strings.Count(rec.Body.String(), "Upstream stream timed out"))
			require.NotContains(t, rec.Body.String(), "response.completed")
		}
		require.Equal(t, primary.ID, pick(model))
		stall(1)
		require.Equal(t, primary.ID, pick(model))
		stall(2)
		require.Equal(t, other.ID, pick(model))
		require.NoError(t, svc.BindStickySession(ctx, nil, "sticky", primary.ID))
		sel, _, err := svc.SelectAccountWithSchedulerForCapability(ctx, nil, "", "sticky", model, nil, OpenAIUpstreamTransportHTTPSSE, "", false, false, true)
		require.NoError(t, err)
		require.NotNil(t, sel)
		if sel.ReleaseFunc != nil {
			sel.ReleaseFunc()
		}
		require.Equal(t, other.ID, sel.Account.ID, "soft stickiness cannot bypass the cooldown")
		require.Equal(t, primary.ID, pick("gpt-5.4"))
		time.Sleep(9 * time.Second)
		require.Equal(t, other.ID, pick(model))
		time.Sleep(time.Second)
		require.Equal(t, primary.ID, pick(model))
		stall(3)
		time.Sleep(44 * time.Second)
		require.Equal(t, other.ID, pick(model))
		time.Sleep(time.Second)
		require.Equal(t, primary.ID, pick(model))
		svc.ReportOpenAIAccountScheduleResult(&primary, model, true, nil)
		stall(4)
		require.Equal(t, primary.ID, pick(model))
	})
}

func TestOpenAIPassthroughIdleBackoffBoundaries(t *testing.T) {
	const model = "gpt-5.5"
	for _, tc := range []struct {
		name  string
		event string
	}{
		{"no_data", ""},
		{"partial_text", `{"type":"response.output_text.delta","delta":"partial"}`},
		{"partial_tool", `{"type":"response.function_call_arguments.delta","delta":"{}"}`},
		{"usage_only", `{"type":"response.in_progress","response":{"usage":{"input_tokens":4}}}`},
		{"oauth", ""},
		{"copilot_sdk", ""},
		{"composite_pool", ""},
		{"ws_bridge", ""},
		{"image", ""},
		{"compact", ""},
		{"native_compaction", ""},
		{"experiment", ""},
		{"first_output", ""},
		{"client_canceled", ""},
		{"write_failed", ""},
		{"flush_failed", ""},
		{"phase_timeout", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				account := &Account{ID: 21, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true, Extra: map[string]any{"openai_passthrough": true}}
				cfg := &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 2, ImageStreamDataIntervalTimeout: 3}}
				svc := &OpenAIGatewayService{cfg: cfg}
				for range 2 {
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
					SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
					ctx := c.Request.Context()
					image := ""
					wantErr := errOpenAISSEIdle
					switch tc.name {
					case "oauth":
						account.Type = AccountTypeOAuth
					case "copilot_sdk":
						account.Extra["openai_copilot_sdk"] = true
					case "composite_pool":
						base := WithCompositeCandidatePlatforms(ctx, []string{PlatformOpenAI, PlatformAnthropic})
						c.Request = c.Request.WithContext(base)
						ctx = WithResolvedTargetPlatform(base, PlatformOpenAI)
					case "ws_bridge":
						SetOpenAIClientTransport(c, OpenAIClientTransportWS)
					case "image":
						image = "gpt-image-1"
					case "compact":
						c.Request.URL.Path = "/v1/responses/compact"
					case "native_compaction":
						c.Set(openAINativeCompactionV2Key, true)
					case "experiment":
						ctx = context.WithValue(ctx, controlledExperimentContextKey{}, &controlledExperimentMode{})
					case "first_output":
						cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = 1
						wantErr = errOpenAISSEFirstOutput
					case "client_canceled":
						client, cancel := context.WithCancel(ctx)
						c.Request = c.Request.WithContext(client)
						cancel()
					case "write_failed":
						c.Writer = &openAICompatFailingWriter{ResponseWriter: c.Writer}
					case "flush_failed":
						c.Writer = &wsResponseTimingFlushFailure{ResponseWriter: c.Writer}
					}
					var data []byte
					if tc.event != "" {
						data = []byte("data: " + tc.event + "\n\n")
					}
					resp := &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"text/event-stream"}},
						Body:       newOpenAICompatBlockingReadCloser(data),
					}
					if tc.name == "phase_timeout" {
						phase, cancel := context.WithCancelCause(ctx)
						cancel(&openAIHTTPPhaseTimeout{phase: "pre_output_budget"})
						resp.Request = c.Request.WithContext(phase)
					}
					result, err := svc.handleStreamingResponsePassthroughWithImage(ctx, resp, c, account, time.Now(), model, model, image)
					require.ErrorIs(t, err, wantErr)
					if tc.name == "flush_failed" {
						require.True(t, result.clientDisconnect)
					}
					if tc.name == "usage_only" {
						require.Equal(t, 4, result.usage.InputTokens)
					}
				}
				require.Equal(t, tc.name == "no_data", svc.isOpenAIAccountModelRuntimeBlocked(account, model))
				require.False(t, svc.isOpenAIAccountRuntimeBlocked(account))
			})
		})
	}
}

func TestOpenAIPassthroughIdleBackoffPreservesOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Start with an existing owner. Normal passthrough does not learn
		// a new owner from an unrelated unbound request.
		owner := &Account{
			ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true, GroupIDs: []int64{715},
			Credentials: map[string]any{"api_key": "fixture"},
			Extra:       map[string]any{"openai_passthrough": true},
		}
		svc := &OpenAIGatewayService{
			cfg:         &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1}},
			accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{*owner}},
		}
		scheduler := &defaultOpenAIAccountScheduler{service: svc}
		req := OpenAIAccountScheduleRequest{Platform: PlatformOpenAI, GroupID: int64Ptr(715), SessionHash: "fixture-session", RequestedModel: "gpt-6-astra"}
		recovery := &openAIAgentRecoveryRequest{
			model: req.RequestedModel, toolResult: true,
			owner: &openAIAgentRecoveryBinding{accountID: owner.ID, config: openAIAgentRecoveryConfig(owner, req.RequestedModel)},
		}
		ctx := context.WithValue(context.Background(), openAIAgentRecoveryContextKey{}, recovery)
		store := svc.getOpenAIWSStateStore()
		const responseID = "resp_fixture_idle"
		require.NoError(t, store.BindResponseAccount(ctx, *req.GroupID, responseID, owner.ID, time.Hour))
		store.BindSessionTurnState(*req.GroupID, req.SessionHash, "turn", time.Hour)
		for range 2 {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: newOpenAICompatBlockingReadCloser(nil)}
			_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, owner, time.Now(), req.RequestedModel, req.RequestedModel)
			require.ErrorIs(t, err, errOpenAISSEIdle)
		}
		var wait *OpenAIAgentRecoveryError
		require.ErrorAs(t, scheduler.checkOpenAIAgentRecoveryCooldown(ctx, req, recovery), &wait)
		require.Equal(t, http.StatusServiceUnavailable, wait.HTTPStatus())
		require.Equal(t, 10*time.Second, time.Until(wait.RetryAt))

		// An existing websocket shares the model backoff, not the HTTP request.
		// Do not erase the continuation's owner when a turn must wait.
		_, err := svc.AdmitOpenAITurn(ctx, nil, owner, req.RequestedModel)
		require.True(t, IsOpenAITurnAdmissionError(err))
		svc.invalidateOpenAIWSTurnStateAfterAdmissionFailure(ctx, *req.GroupID, req.SessionHash, responseID, owner.ID, err)
		got, err := store.GetResponseAccount(ctx, *req.GroupID, responseID)
		require.NoError(t, err)
		require.Equal(t, owner.ID, got)
		turn, ok := store.GetSessionTurnState(*req.GroupID, req.SessionHash)
		require.True(t, ok)
		require.Equal(t, "turn", turn)
		time.Sleep(10 * time.Second)
		require.NoError(t, scheduler.checkOpenAIAgentRecoveryCooldown(ctx, req, recovery))
		_, err = svc.AdmitOpenAITurn(ctx, nil, owner, req.RequestedModel)
		require.NoError(t, err)

		// A quality gate has the same public reason, not the same lifetime.
		svc.invalidateOpenAIWSTurnStateAfterAdmissionFailure(ctx, *req.GroupID, req.SessionHash, responseID, owner.ID, denyOpenAITurn("model_runtime_blocked"))
		got, err = store.GetResponseAccount(ctx, *req.GroupID, responseID)
		require.NoError(t, err)
		require.Zero(t, got)
	})
}
