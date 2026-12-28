package handler

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const dispatchFrame = `{"type":"response.create","model":"gpt-5.1","stream":true,"input":"hello"}`
const dispatchDelta = `data: {"type":"response.output_text.delta","delta":"ok"}` + "\n\n"

type dispatchRepo struct {
	adaptiveFailoverAccountRepoStub
	modelCooldown atomic.Int64
}

func (r *dispatchRepo) SetModelRateLimit(_ context.Context, id int64, model string, until time.Time, _ ...string) error {
	if model != "" && until.After(time.Now()) {
		r.modelCooldown.Store(id)
	}
	return nil
}

func dispatchHarness(t *testing.T, url string, repo *dispatchRepo, second bool) *openAIWSPassthroughHandlerHarness {
	return newOpenAIWSPassthroughHandlerHarnessWithKey(t, url, nil, map[string]string{service.SettingKeyCyberSessionBlockEnabled: "false", service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeEnabled}, nil, func(k *service.APIKey) { k.AllowLongContext = true }, func(a *service.Account, cfg *config.Config, _ *service.HTTPUpstream, r *service.AccountRepository) {
		a.Extra = map[string]any{"openai_apikey_responses_websockets_v2_enabled": false, "openai_apikey_responses_websockets_v2_mode": service.OpenAIWSIngressModeOff}
		cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
		repo.openAIWSFailoverHandlerAccountRepoStub = &openAIWSFailoverHandlerAccountRepoStub{accounts: []service.Account{*a}}
		if second {
			b := *a
			b.ID++
			b.Priority = 100
			b.Credentials = map[string]any{"api_key": "sk-second", "base_url": url}
			repo.accounts = append(repo.accounts, b)
		}
		*r = repo
	})
}

func dispatchUsage(t *testing.T, h *openAIWSPassthroughHandlerHarness) *service.UsageLog {
	t.Helper()
	select {
	case u := <-h.usageLogs:
		return u
	case <-time.After(3 * time.Second):
		t.Fatal("missing usage")
		return nil
	}
}

func TestIssue1493Dispatch(t *testing.T) {
	var posts atomic.Int32
	bodies := make(chan string, 4)
	auth := make(chan string, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies <- string(body)
		auth <- r.Header.Get("Authorization")
		n := posts.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, dispatchDelta)
		if n == 1 {
			fmt.Fprint(w, `data: {"type":"response.completed","response":{"id":"resp_first","model":"gpt-5.1","status":"completed","output":[{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}","status":"completed"}],"usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}}`+"\n\n")
			return
		}
		writeAdaptiveBridgeSSEResponse(w, fmt.Sprintf("resp_%d", n))
	}))
	defer upstream.Close()
	repo := &dispatchRepo{}
	h := dispatchHarness(t, upstream.URL, repo, true)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"hello","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}`)))
	require.Equal(t, "resp_first", readCompletedWSResponseID(t, ctx, h.clientConn))
	u := dispatchUsage(t, h)
	require.EqualValues(t, 9951, u.AccountID)
	require.Equal(t, "Bearer sk-test", <-auth)
	<-bodies
	require.NoError(t, repo.SetRateLimited(ctx, u.AccountID, time.Now().Add(time.Hour)))
	require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","previous_response_id":"resp_first","input":[{"type":"function_call_output","call_id":"call_1","output":"done"}]}`)))
	require.Equal(t, "resp_2", readCompletedWSResponseID(t, ctx, h.clientConn))
	v := dispatchUsage(t, h)
	require.EqualValues(t, 9952, v.AccountID)
	require.Equal(t, "Bearer sk-second", <-auth)
	body := <-bodies
	require.False(t, gjson.Get(body, "previous_response_id").Exists())
	require.Contains(t, body, "hello")
	require.Contains(t, body, `"type":"function_call"`)
	require.Contains(t, body, "function_call_output")
	require.Equal(t, "lookup", gjson.Get(body, "tools.0.name").String())
	require.NotNil(t, v.FirstTokenMs)
	resp, err := http.Post(strings.Replace(h.wsURL, "ws://", "http://", 1), "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	require.Equal(t, 200, resp.StatusCode, string(out))
	httpUsage := dispatchUsage(t, h)
	require.False(t, httpUsage.OpenAIWSMode)
	require.True(t, v.OpenAIWSMode)
	require.Equal(t, httpUsage.InputTokens, v.InputTokens)
	require.Equal(t, httpUsage.OutputTokens, v.OutputTokens)
	require.Positive(t, v.TotalCost)
	require.Equal(t, httpUsage.TotalCost, v.TotalCost)
	require.Equal(t, httpUsage.ActualCost, v.ActualCost)
	require.EqualValues(t, 3, posts.Load())
	require.Empty(t, h.usageLogs)
}

func TestIssue1493Errors(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
	}{{"model_not_found", 404}, {"insufficient_quota", 429}, {service.OpenAIWSSSEIncompleteCode, 200}} {
		t.Run(tc.code, func(t *testing.T) {
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tc.status == 200 {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, dispatchDelta)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"error":{"type":"invalid_request_error","code":%q,"message":"request rejected"}}`, tc.code)
			}))
			defer up.Close()
			repo := &dispatchRepo{}
			h := dispatchHarness(t, up.URL, repo, tc.status == 200)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(dispatchFrame)))
			_, raw, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			if tc.status == 200 {
				require.Equal(t, "response.output_text.delta", gjson.GetBytes(raw, "type").String())
				_, raw, err = h.clientConn.Read(ctx)
				require.NoError(t, err)
				require.Equal(t, "response.failed", gjson.GetBytes(raw, "type").String())
				require.Equal(t, tc.code, gjson.GetBytes(raw, "response.error.code").String())
			} else {
				require.Equal(t, "error", gjson.GetBytes(raw, "type").String(), string(raw))
				require.Equal(t, tc.code, gjson.GetBytes(raw, "error.code").String(), string(raw))
				require.EqualValues(t, tc.status, gjson.GetBytes(raw, "status").Int())
			}
			_, _, err = h.clientConn.Read(ctx)
			require.Error(t, err)
			select {
			case <-h.handlerDone:
			case <-ctx.Done():
				t.Fatal("handler did not finish")
			}
			if tc.status == 404 {
				require.EqualValues(t, 9951, repo.modelCooldown.Load())
			}
			if tc.status == 429 {
				require.Equal(t, []int64{9951}, repo.rateLimitedIDs)
			}
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestIssue1493PairedTTFT(t *testing.T) {
	var n atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, dispatchDelta)
		_ = http.NewResponseController(w).Flush()
		writeAdaptiveBridgeSSEResponse(w, fmt.Sprintf("resp_%d", n.Add(1)))
	}))
	defer up.Close()
	h := dispatchHarness(t, up.URL, &dispatchRepo{}, false)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var direct, bridge []time.Duration
	for i := 0; i < 55; i++ {
		start := time.Now()
		resp, err := http.Post(up.URL+"/v1/responses", "application/json", strings.NewReader(`{"model":"gpt-5.1","stream":true,"input":"hello"}`))
		require.NoError(t, err)
		line, err := bufio.NewReader(resp.Body).ReadString('\n')
		d := time.Since(start)
		require.NoError(t, err)
		require.Contains(t, line, "output_text.delta")
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		start = time.Now()
		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(dispatchFrame)))
		_, frame, err := h.clientConn.Read(ctx)
		b := time.Since(start)
		require.NoError(t, err)
		require.Equal(t, "response.output_text.delta", gjson.GetBytes(frame, "type").String())
		readCompletedWSResponseID(t, ctx, h.clientConn)
		dispatchUsage(t, h)
		if i >= 5 {
			direct = append(direct, d)
			bridge = append(bridge, b)
		}
	}
	for name, samples := range map[string][]time.Duration{"direct": direct, "bridge": bridge} {
		sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
		t.Logf("%s n=50 p50=%v p95=%v", name, samples[24], samples[47])
	}
}
