//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGroupFailoverHTTPBudgetsSurviveFreshGin(t *testing.T) {
	for _, phase := range []string{"upload_timeout", "pre_output_budget"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := &config.Config{}
				if phase == "upload_timeout" {
					cfg.Gateway.OpenAIUploadTimeoutSeconds = 3
				} else {
					cfg.Gateway.OpenAIPreOutputBudgetSeconds = 3
				}
				svc := &OpenAIGatewayService{cfg: cfg}
				root := WithAPIKeyGroupFailover(context.Background(), NewAPIKeyGroupFailover())
				attempt := func() (*http.Request, *openAIHTTPPhaseGuard) {
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					ctx := svc.withOpenAIHTTPBudget(root, c)
					req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil).WithContext(ctx)
					return svc.guardOpenAIHTTPRequest(req, &Account{ID: 1, Platform: PlatformOpenAI})
				}
				firstReq, first := attempt()
				time.Sleep(2 * time.Second)
				first.close()
				nextReq, next := attempt()
				defer next.close()
				require.Same(t, firstReq.Context().Value(openAIHTTPBudgetKey{}), nextReq.Context().Value(openAIHTTPBudgetKey{}))
				time.Sleep(1500 * time.Millisecond)
				synctest.Wait()
				var phaseErr *openAIHTTPPhaseTimeout
				require.ErrorAs(t, context.Cause(nextReq.Context()), &phaseErr)
				require.Equal(t, phase, phaseErr.phase)
			})
		})
	}
}

func TestGroupFailoverProbeSkipsModelCooldown(t *testing.T) {
	base, group := issue1081RoutingContext(t, true, []int64{1})
	account := issue1081RoutingAccount(10, 1, 1)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	openai := &OpenAIGatewayService{cfg: cfg}
	router := GatewayGroupRouter{GatewayService: &GatewayService{accountRepo: newGroupAwareMockRepo([]Account{account}), cfg: cfg}, OpenAI: openai}
	transient := openai.getOpenAIAccountModelTransientState()
	model := openAIAccountModelTransientModel(canonicalOpenAIAccountSchedulingModel(&account, issue1081RoutingModel))
	transient.recordFailure(account.ID, model, time.Now())
	transient.recordFailure(account.ID, model, time.Now())
	state := NewAPIKeyGroupFailover()
	key := &APIKey{ID: 1, UserID: 8, User: &User{ID: 8}, GroupIDs: []int64{1, 2}, GroupID: &group.ID, Group: group}
	require.True(t, state.Activate(key, []byte(`{"model":"fixture","input":"ok"}`), true))
	ctx := WithAPIKeyGroupFailover(base, state)
	probe, err := router.ProbeAPIKeyGroup(ctx, group, issue1081RoutingModel, "token")
	require.NoError(t, err)
	require.False(t, probe.Available)
	probe, err = router.ProbeAPIKeyGroup(base, group, issue1081RoutingModel, "token")
	require.NoError(t, err)
	require.True(t, probe.Available, "disabled must not apply the new probe")
	const public = "fixture-public-alias"
	openai.channelService = newTestChannelService(makeStandardRepo(Channel{
		ID: 3, Status: StatusActive, GroupIDs: []int64{group.ID},
		ModelMapping: map[string]map[string]string{PlatformOpenAI: {public: issue1081RoutingModel}},
	}, map[int64]string{group.ID: PlatformOpenAI}))
	probe, err = router.ProbeAPIKeyGroup(ctx, group, public, "token")
	require.NoError(t, err)
	require.False(t, probe.Available, "public alias must not escape the mapped model's cooldown")
	transient.recordSuccess(account.ID, model)
	for _, name := range []string{issue1081RoutingModel, public} {
		probe, err = router.ProbeAPIKeyGroup(ctx, group, name, "token")
		require.NoError(t, err)
		require.True(t, probe.Available, "probe and final selection must use the same model: %s", name)
	}
}

func TestGroupFailoverShortTailStillSwitchesOnErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := NewAPIKeyGroupFailover()
		defer state.Close()
		ctx := WithAPIKeyGroupFailover(context.Background(), state)
		body := []byte(`{"model":"fixture","input":"hello","stream":true}`)
		key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupIDs: []int64{1, 2, 3, 4, 5}}
		deadline := time.Now().Add(APIKeyGroupFailoverResponseWindow)
		for i, id := range key.GroupIDs {
			key.GroupID, key.Group = &id, &Group{ID: id, Platform: PlatformOpenAI}
			require.True(t, state.Activate(key, body, true))
			state.Select(key)
			state.StartResponseWindow(ctx, APIKeyGroupFailoverResponseWindow)
			require.Equal(t, deadline, state.window.deadline)
			cutover, ok := state.GroupQueueDeadline()
			if i < 2 {
				require.True(t, ok)
				require.GreaterOrEqual(t, time.Until(cutover), 5*time.Second)
				time.Sleep(time.Until(cutover))
				require.True(t, state.GroupRetryDue())
				state.observeUpstreamResult(ctx, nil, &apiKeyGroupAttemptTimeout{submitted: true})
			} else {
				require.False(t, ok, "short tail must not create more timed cutovers")
				require.True(t, state.SuppressHeartbeat())
				state.observeUpstreamResult(ctx, &http.Response{StatusCode: 502}, nil)
			}
			require.True(t, state.ForwardFailure(ctx))
			if i < len(key.GroupIDs)-1 {
				require.Equal(t, body, state.Next(ctx))
			} else {
				require.Nil(t, state.Next(ctx))
			}
		}
	})
}

func TestGroupFailoverWindowSurvivesAttemptOwnerCleanup(t *testing.T) {
	state, c := failoverWindowFixture(t, time.Minute)
	ctx, cancel := context.WithCancel(c.Request.Context())
	state.observeUpstreamResult(ctx, nil, io.EOF)
	require.True(t, state.ForwardFailure(ctx))
	cancel()
	// Next receives the logical inbound request, not the canceled attempt owner.
	require.NotNil(t, state.Next(state.parent))
}

func TestGroupFailoverProgressDisarmsAlreadyRunningTimer(t *testing.T) {
	for _, reason := range []string{"usage", "output"} {
		t.Run(reason, func(t *testing.T) {
			state, c := failoverWindowFixture(t, 120*time.Millisecond)
			req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil).WithContext(c.Request.Context())
			req, guard := guardGroupFailoverAttempt(req)
			require.NotNil(t, guard)
			defer guard.close()
			if reason == "usage" {
				state.observeProgress(&OpenAIUsage{InputTokens: 1}, false)
			} else {
				state.OutputStarted()
			}
			select {
			case <-req.Context().Done():
				t.Fatal("progress must keep a healthy upstream alive")
			case <-time.After(150 * time.Millisecond):
			}
			require.False(t, state.SuppressHeartbeat())
			require.False(t, state.ForwardFailure(c.Request.Context()))
		})
	}
}

func TestGroupFailoverClientCancelReachesDetachedAttempt(t *testing.T) {
	root, cancel := context.WithCancel(context.Background())
	state, c := failoverWindowFixture(t, time.Minute)
	state.mu.Lock()
	state.parent, state.window.parent = root, root
	state.mu.Unlock()
	// Model egress detachment: cancellation must be relayed by the group guard.
	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil).WithContext(context.WithoutCancel(c.Request.Context()))
	req, guard := guardGroupFailoverAttempt(req)
	require.NotNil(t, guard)
	defer guard.close()
	cancel()
	select {
	case <-req.Context().Done():
		require.ErrorIs(t, req.Context().Err(), context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("detached pre-output attempt ignored client cancellation")
	}
	require.False(t, state.SuppressHeartbeat())
}

func TestGroupFailoverKeepaliveFrameAcrossWindowExpiry(t *testing.T) {
	state, seeded := failoverWindowFixture(t, 160*time.Millisecond)
	c, rec := newKeepaliveForwardContext()
	c.Request = seeded.Request
	// Last group has no cutover; only the global silence deadline remains.
	state.mu.Lock()
	state.window.groupDeadline = time.Time{}
	state.mu.Unlock()
	pr, pw := io.Pipe()
	defer pw.Close()
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: pr}
	svc := newKeepaliveForwardService(0)
	svc.cfg = &config.Config{} // No periodic heartbeat: exercise upstream framing only.
	finished := make(chan error, 1)
	go func() {
		_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI}, time.Now(), "fixture", "fixture")
		finished <- err
	}()
	_, err := io.WriteString(pw, "event: keepalive\n"+upstreamKeepaliveData+"\n")
	require.NoError(t, err)
	// Deliver the rest of the same event after silence expires. Its prefix and
	// suffix must remain suppressed as one frame; the next frame must be intact.
	time.Sleep(210 * time.Millisecond)
	_, err = io.WriteString(pw, "\n"+upstreamKeepaliveEvent+"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
	require.NoError(t, err)
	_ = pw.Close()
	select {
	case err := <-finished:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("stream did not finish")
	}
	body := rec.Body.String()
	require.True(t, strings.HasPrefix(body, upstreamKeepaliveEvent), body)
	require.Equal(t, 1, strings.Count(body, `"type":"keepalive"`), body)
	require.Contains(t, body, `"delta":"ok"`)
}

func TestGroupFailoverNonStreamingHasNoResponseWindow(t *testing.T) {
	state := NewAPIKeyGroupFailover()
	id := int64(1)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	require.True(t, state.Activate(key, []byte(`{"model":"fixture","input":"hello","stream":false}`), true))
	state.Select(key)
	ctx := WithAPIKeyGroupFailover(context.Background(), state)
	state.StartResponseWindow(ctx, time.Second)
	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil).WithContext(ctx)
	_, guard := guardGroupFailoverAttempt(req)
	require.Nil(t, guard, "buffered unary output cannot safely use the streaming cutoff")
	require.False(t, state.SuppressHeartbeat())
}

func TestGroupFailoverExpiredGroupNeverSubmits(t *testing.T) {
	state, c := failoverWindowFixture(t, time.Minute)
	state.mu.Lock()
	state.window.groupDeadline = time.Now().Add(-time.Second)
	state.mu.Unlock()
	transport := &recordingOKUpstream{}
	svc := &OpenAIGatewayService{httpUpstream: transport}
	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil).WithContext(c.Request.Context())
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	resp, err := svc.doOpenAIProxyAttempt(req, account, runtimeProxyEgress{proxyID: 0})
	require.Nil(t, resp)
	var timeout *apiKeyGroupAttemptTimeout
	require.ErrorAs(t, err, &timeout)
	require.False(t, timeout.submitted)
	require.Zero(t, transport.calls, "an elapsed group budget cannot submit another POST")
}

func TestGroupFailoverProgressiveUsageBypassesTransportReadAhead(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(map[bool]string{false: "native", true: "passthrough"}[passthrough], func(t *testing.T) {
			_, c := failoverWindowFixture(t, time.Second)
			account := relayTestAccount(1, "https://example.test")
			settings := DefaultRequestFailoverSettings()
			settings.Enabled = true
			flow := &RequestFailover{settings: settings, maxSwitches: 3, sites: make(map[string]*failedSite)}
			flow.turn = &failoverTurn{account: account, site: "example.test"}
			ctx := context.WithValue(c.Request.Context(), requestFailoverContextKey{}, flow)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.test/v1/responses", strings.NewReader(`{"model":"fixture","input":"hello","stream":true}`))
			require.NoError(t, err)
			req, guard := guardGroupFailoverAttempt(req)
			require.NotNil(t, guard)
			reader, writer := io.Pipe()
			defer writer.Close()
			t.Cleanup(func() { _ = reader.Close() })
			response := make(chan *http.Response, 1)
			errors := make(chan error, 1)
			go func() {
				res, err := sendWithFailover(req, account, func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil
				})
				res, err = guard.finish(res, err)
				response <- res
				errors <- err
			}()
			var resp *http.Response
			select {
			case resp = <-response:
			case <-time.After(250 * time.Millisecond):
				_ = reader.Close()
				t.Fatal("raw transport read-ahead hid the response from the usage parser")
			}
			require.NoError(t, <-errors)
			defer resp.Body.Close()
			parsed := make(chan *OpenAIUsage, 1)
			parseErr := make(chan error, 1)
			go func() {
				svc := newKeepaliveForwardService(0)
				if passthrough {
					res, err := svc.handleStreamingResponsePassthrough(ctx, resp, c, account, time.Now(), "fixture", "fixture")
					parsed <- res.usage
					parseErr <- err
				} else {
					res, err := svc.handleStreamingResponse(ctx, resp, c, account, time.Now(), "fixture", "fixture")
					parsed <- res.usage
					parseErr <- err
				}
			}()
			_, err = io.WriteString(writer, "event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":3,\"output_tokens\":1}}}\n\n")
			require.NoError(t, err)
			select {
			case <-req.Context().Done():
				t.Fatal("progressive usage must disarm the group timer")
			case <-time.After(650 * time.Millisecond):
			}
			_, err = io.WriteString(writer, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_usage\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":3,\"output_tokens\":1}}}\n\n")
			require.NoError(t, err)
			_ = writer.Close()
			select {
			case usage := <-parsed:
				require.Equal(t, 3, usage.InputTokens)
				require.Equal(t, 1, usage.OutputTokens)
				require.NoError(t, <-parseErr)
			case <-time.After(time.Second):
				t.Fatal("stream did not finish")
			}
		})
	}
}
