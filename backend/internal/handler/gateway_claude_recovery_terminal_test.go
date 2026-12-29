//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const terminalRecoveryRequest = `{"model":"claude-opus-5-5","stream":true,"max_tokens":8192,"tools":[{"name":"Lookup","input_schema":{"type":"object","properties":{"key":{"type":"string"}},"required":["key"],"additionalProperties":false}}],"messages":[{"role":"user","content":"synthetic fixture only"}]}`
const terminalRecoveryBrokenText = `<tool_calls>[{"name":"Lookup","arguments":{"key":"fixture"}</tool_calls>`
const terminalRecoverySafety = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"safety_error\",\"message\":\"Synthetic request declined\"}}\n\n"

type terminalRecoveryStep struct {
	payload       string
	status        int
	sendErr       error
	readErr       error
	waitKeepalive bool
}

type terminalRecoveryBody struct {
	io.Reader
	once   sync.Once
	closed *atomic.Int32
}

func (b *terminalRecoveryBody) Close() error {
	b.once.Do(func() { b.closed.Add(1) })
	return nil
}

type terminalRecoveryReadError struct{ err error }

func (r terminalRecoveryReadError) Read([]byte) (int, error) { return 0, r.err }

type terminalRecoveryUpstream struct {
	service.HTTPUpstream
	t         *testing.T
	steps     []terminalRecoveryStep
	keepalive <-chan struct{}
	mu        sync.Mutex
	accounts  []int64
	bodies    []string
	closed    atomic.Int32
}

func (u *terminalRecoveryUpstream) DoWithTLS(req *http.Request, _ string, accountID int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, err
	}
	u.mu.Lock()
	u.accounts = append(u.accounts, accountID)
	u.bodies = append(u.bodies, string(body))
	attempt := len(u.accounts)
	u.mu.Unlock()
	if attempt > len(u.steps) {
		// The resend runs in a goroutine: report without Fatal/Goexit so the
		// real handler can unwind and the request-count oracle can also run.
		u.t.Errorf("forbidden upstream request %d", attempt)
		return nil, errors.New("unexpected upstream request")
	}
	step := u.steps[attempt-1]
	if step.waitKeepalive {
		select {
		case <-u.keepalive:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	if step.sendErr != nil {
		return nil, step.sendErr
	}
	status := step.status
	if status == 0 {
		status = http.StatusOK
	}
	var reader io.Reader = strings.NewReader(step.payload)
	if step.readErr != nil {
		reader = io.MultiReader(reader, terminalRecoveryReadError{step.readErr})
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "X-Request-Id": []string{fmt.Sprintf("synthetic-attempt-%d", attempt)}},
		Body:       &terminalRecoveryBody{Reader: reader, closed: &u.closed},
	}, nil
}

type terminalRecoveryWriter struct {
	gin.ResponseWriter
	once      sync.Once
	keepalive chan struct{}
}

func (w *terminalRecoveryWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if err == nil && strings.HasPrefix(string(p), ": claude-tool-recovery") {
		w.once.Do(func() { close(w.keepalive) })
	}
	return n, err
}

func (w *terminalRecoveryWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

// Build only fictitious protocol frames. No tool or provider is ever invoked.
func terminalRecoveryStream(t *testing.T, text, reason string, input, output int, native bool) string {
	t.Helper()
	events := []map[string]any{{"type": "message_start", "message": map[string]any{
		"id": "msg_synthetic", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{}, "stop_reason": nil,
		"usage": map[string]any{"input_tokens": input, "output_tokens": 0},
	}}}
	block := map[string]any{"type": "text", "text": ""}
	delta := map[string]any{"type": "text_delta", "text": text}
	if native {
		block = map[string]any{"type": "tool_use", "id": "toolu_synthetic", "name": "Lookup", "input": map[string]any{}}
		delta = map[string]any{"type": "input_json_delta", "partial_json": `{"key":"fixture"}`}
	}
	events = append(events,
		map[string]any{"type": "content_block_start", "index": 0, "content_block": block},
		map[string]any{"type": "content_block_delta", "index": 0, "delta": delta},
		map[string]any{"type": "content_block_stop", "index": 0},
		map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": reason}, "usage": map[string]any{"output_tokens": output}},
		map[string]any{"type": "message_stop"},
	)
	var out strings.Builder
	for _, event := range events {
		data, err := json.Marshal(event)
		require.NoError(t, err)
		_, err = fmt.Fprintf(&out, "event: %s\ndata: %s\n\n", event["type"], data)
		require.NoError(t, err)
	}
	return out.String()
}

type terminalRecoveryRun struct {
	rec      *httptest.ResponseRecorder
	c        *gin.Context
	upstream *terminalRecoveryUpstream
	billing  *compatStreamUsageBillingRepo
	usage    *openAIWSUsageHandlerUsageLogRepoStub
}

func runTerminalRecoveryHandler(t *testing.T, passthrough, enabled bool, settings *service.SettingService, steps ...terminalRecoveryStep) terminalRecoveryRun {
	t.Helper()
	cfg := &config.Config{}
	groupID := int64(9550)
	group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive, RateMultiplier: 1}
	accounts := make([]*service.Account, 0, 2)
	for i, id := range []int64{9551, 9552} {
		accounts = append(accounts, &service.Account{
			ID: id, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: i,
			Credentials:   map[string]any{"api_key": "synthetic-key"},
			Extra:         map[string]any{"anthropic_passthrough": passthrough, "claude_tool_text_recovery": enabled},
			AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: groupID}},
		})
	}
	keepalive := make(chan struct{})
	run := terminalRecoveryRun{
		rec: httptest.NewRecorder(), upstream: &terminalRecoveryUpstream{t: t, steps: steps, keepalive: keepalive},
		billing: &compatStreamUsageBillingRepo{}, usage: &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)},
	}
	snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: accounts}, nil, nil, nil, nil)
	gw := service.NewGatewayService(
		nil, &fakeGroupRepo{group: group}, run.usage, run.billing, nil, nil, nil, nil, cfg,
		snapshot, nil, service.NewBillingService(cfg, nil), &service.RateLimitService{}, nil, nil, run.upstream,
		&service.DeferredService{}, nil, nil, nil, nil, settings, nil, nil, nil, nil, nil, nil,
	)
	billingCache := service.NewBillingCacheService(newHandlerInflightCache(100), nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	h := &GatewayHandler{
		gatewayService: gw, billingCacheService: billingCache, cfg: cfg, maxAccountSwitches: 2,
		concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0),
	}
	c, _ := gin.CreateTestContext(run.rec)
	run.c = c
	c.Writer = &terminalRecoveryWriter{ResponseWriter: c.Writer, keepalive: keepalive}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(terminalRecoveryRequest)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
		ID: 9553, UserID: 9554, GroupID: &groupID, Group: group, User: &service.User{ID: 9554, Balance: 100},
	})
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9554})
	h.Messages(c)
	return run
}

func TestGatewayMessagesClaudeRecoveryTerminalBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	bad := terminalRecoveryStream(t, terminalRecoveryBrokenText, "end_turn", 11, 2935, false)
	startOnly := strings.Split(terminalRecoveryStream(t, "unused", "end_turn", 5, 3, false), "\n\n")[0] + "\n\n"
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			name       string
			second     terminalRecoveryStep
			wantError  string
			wantInput  int
			wantOutput int
		}{
			{name: "safety before keepalive", second: terminalRecoveryStep{payload: terminalRecoverySafety}, wantError: "safety_error"},
			{name: "safety after keepalive", second: terminalRecoveryStep{payload: terminalRecoverySafety, waitKeepalive: true}, wantError: "safety_error"},
			{name: "protocol exhausted", second: terminalRecoveryStep{payload: bad}, wantError: "tool_call_markup_as_text", wantInput: 11, wantOutput: 2935},
			{name: "empty stream", wantError: "stream_incomplete"},
			{name: "first read failure", second: terminalRecoveryStep{readErr: errors.New("synthetic read failure")}, wantError: "stream_read_error"},
			{name: "resend transport failure", second: terminalRecoveryStep{sendErr: errors.New("synthetic send failure")}, wantError: "tool_call_markup_as_text", wantInput: 11, wantOutput: 2935},
			{name: "safety after measured usage", second: terminalRecoveryStep{payload: startOnly + terminalRecoverySafety}, wantError: "safety_error", wantInput: 5},
		} {
			t.Run(fmt.Sprintf("passthrough=%t/%s", passthrough, tc.name), func(t *testing.T) {
				run := runTerminalRecoveryHandler(t, passthrough, true, nil, terminalRecoveryStep{payload: bad}, tc.second)
				run.upstream.mu.Lock()
				defer run.upstream.mu.Unlock()
				if passthrough {
					require.Equal(t, []int64{9551}, run.upstream.accounts)
					require.Equal(t, bad, run.rec.Body.String(), "original first payload, without recovery")
					require.Equal(t, int32(1), run.upstream.closed.Load())
					run.billing.mu.Lock()
					defer run.billing.mu.Unlock()
					require.Len(t, run.billing.commands, 1)
					require.Equal(t, 11, run.billing.commands[0].InputTokens)
					require.Equal(t, 2935, run.billing.commands[0].OutputTokens)
					return
				}

				require.Equal(t, []int64{9551, 9551}, run.upstream.accounts, "no third request or account switch")
				require.Equal(t, run.upstream.bodies[0], run.upstream.bodies[1])
				wantClosed := int32(2)
				if tc.second.sendErr != nil {
					wantClosed = 1
				}
				require.Equal(t, wantClosed, run.upstream.closed.Load())
				out := run.rec.Body.String()
				require.Contains(t, out, tc.wantError)
				terminals := strings.Count(out, "event: error\n")
				if strings.Contains(run.rec.Header().Get("Content-Type"), "application/json") {
					terminals = 1
					require.True(t, json.Valid(run.rec.Body.Bytes()))
				}
				require.Equal(t, 1, terminals, "exactly one terminal error")
				require.NotContains(t, out, `"type":"tool_use"`)
				require.NotContains(t, out, "event: message_stop")
				require.NotContains(t, out, terminalRecoveryBrokenText)
				if tc.second.waitKeepalive {
					require.Contains(t, out, ": claude-tool-recovery")
				}
				events, ok := run.c.Get(service.OpsUpstreamErrorsKey)
				require.True(t, ok)
				diagnostic, err := json.Marshal(events)
				require.NoError(t, err)
				require.Contains(t, string(diagnostic), "invalid_text_call")
				require.Contains(t, string(diagnostic), "2935")
				require.NotContains(t, string(diagnostic), "synthetic-key")
				run.billing.mu.Lock()
				defer run.billing.mu.Unlock()
				if tc.wantInput == 0 {
					require.Empty(t, run.billing.commands, "discarded usage is not customer usage")
					require.Empty(t, run.usage.created)
				} else {
					require.Len(t, run.billing.commands, 1)
					require.Equal(t, tc.wantInput, run.billing.commands[0].InputTokens)
					require.Equal(t, tc.wantOutput, run.billing.commands[0].OutputTokens)
					require.Len(t, run.usage.created, 1)
				}
			})
		}
	}
}

func TestGatewayMessagesClaudeRecoveryCompatibility(t *testing.T) {
	gin.SetMode(gin.TestMode)
	bad := terminalRecoveryStream(t, terminalRecoveryBrokenText, "end_turn", 11, 2935, false)
	good := terminalRecoveryStream(t, "fixture complete", "end_turn", 5, 17, false)
	native := terminalRecoveryStream(t, "", "tool_use", 5, 17, true)
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			name    string
			enabled bool
			steps   []terminalRecoveryStep
			want    []int64
			output  int
			failure bool
		}{
			{name: "ordinary success", enabled: true, steps: []terminalRecoveryStep{{payload: good}}, want: []int64{9551}, output: 17},
			{name: "native tool success", enabled: true, steps: []terminalRecoveryStep{{payload: native}}, want: []int64{9551}, output: 17},
			{name: "recovered final usage", enabled: true, steps: []terminalRecoveryStep{{payload: bad}, {payload: native}}, want: []int64{9551, 9551}, output: 17},
			{name: "disabled guard", steps: []terminalRecoveryStep{{payload: bad}}, want: []int64{9551}, output: 2935, failure: true},
			{name: "unconsumed failover", enabled: true, steps: []terminalRecoveryStep{{status: http.StatusInternalServerError, payload: `{"type":"error","error":{"type":"api_error","message":"synthetic unavailable"}}`}, {payload: good}}, want: []int64{9551, 9552}, output: 17},
		} {
			t.Run(fmt.Sprintf("passthrough=%t/%s", passthrough, tc.name), func(t *testing.T) {
				run := runTerminalRecoveryHandler(t, passthrough, tc.enabled, service.NewSettingService(failoverSettingRepo{}, &config.Config{}), tc.steps...)
				run.upstream.mu.Lock()
				defer run.upstream.mu.Unlock()
				if passthrough {
					require.Equal(t, []int64{9551}, run.upstream.accounts)
					require.Equal(t, tc.steps[0].payload, run.rec.Body.String())
					require.Equal(t, int32(1), run.upstream.closed.Load())
					run.billing.mu.Lock()
					defer run.billing.mu.Unlock()
					if tc.steps[0].status >= 300 {
						require.Equal(t, tc.steps[0].status, run.rec.Code)
						require.Empty(t, run.billing.commands)
						require.Empty(t, run.usage.created)
					} else {
						require.Len(t, run.billing.commands, 1)
						output := 17
						if tc.steps[0].payload == bad {
							output = 2935
						}
						require.Equal(t, output, run.billing.commands[0].OutputTokens)
					}
					return
				}

				require.Equal(t, tc.want, run.upstream.accounts)
				require.Equal(t, int32(len(tc.steps)), run.upstream.closed.Load())
				out := run.rec.Body.String()
				if tc.failure {
					require.NotContains(t, out, "event: message_stop")
				} else {
					require.Equal(t, 1, strings.Count(out, "event: message_stop\n"))
					require.NotContains(t, out, "event: error")
				}
				run.billing.mu.Lock()
				defer run.billing.mu.Unlock()
				if tc.output == 0 {
					require.Empty(t, run.billing.commands)
				} else {
					require.Len(t, run.billing.commands, 1)
					require.Equal(t, tc.output, run.billing.commands[0].OutputTokens)
					require.Len(t, run.usage.created, 1)
				}
			})
		}
	}
}
