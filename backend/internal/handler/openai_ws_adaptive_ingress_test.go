package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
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

type adaptiveFailoverAccountRepoStub struct {
	*openAIWSFailoverHandlerAccountRepoStub
}

func (s *adaptiveFailoverAccountRepoStub) SetError(_ context.Context, id int64, errMsg string) error {
	for i := range s.accounts {
		if s.accounts[i].ID == id {
			s.accounts[i].Status = service.StatusError
			s.accounts[i].ErrorMessage = errMsg
			break
		}
	}
	return nil
}

func (s *adaptiveFailoverAccountRepoStub) SetTempUnschedulable(_ context.Context, id int64, until time.Time, reason string) error {
	for i := range s.accounts {
		if s.accounts[i].ID == id {
			u := until
			s.accounts[i].TempUnschedulableUntil = &u
			s.accounts[i].TempUnschedulableReason = reason
			break
		}
	}
	return nil
}

func (s *adaptiveFailoverAccountRepoStub) ClearTempUnschedulable(_ context.Context, _ int64) error {
	return nil
}

func (s *adaptiveFailoverAccountRepoStub) ClearRateLimit(_ context.Context, _ int64) error {
	return nil
}

func (s *adaptiveFailoverAccountRepoStub) UpdateExtra(_ context.Context, _ int64, _ map[string]any) error {
	return nil
}

func writeAdaptiveBridgeSSEResponse(w http.ResponseWriter, responseID string) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(
		w,
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":%q,\"object\":\"response\",\"model\":\"gpt-5.1\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}],\"usage\":{\"input_tokens\":4,\"output_tokens\":2,\"total_tokens\":6}}}\n\n",
		responseID,
	)
}

func readCompletedWSResponseID(t *testing.T, ctx context.Context, conn *coderws.Conn) string {
	t.Helper()
	for {
		_, raw, err := conn.Read(ctx)
		require.NoError(t, err)
		eventType := gjson.GetBytes(raw, "type").String()
		if eventType == "response.completed" {
			return gjson.GetBytes(raw, "response.id").String()
		}
		if eventType == "error" || eventType == "response.failed" {
			t.Fatalf("unexpected error frame: %s", string(raw))
		}
	}
}

func TestOpenAIWSAdaptiveIngress_MixedPoolHTTPOnlyAccountBridgesWithoutDisconnect(t *testing.T) {
	var wsHandshakes atomic.Int32
	var httpPosts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			wsHandshakes.Add(1)
			http.Error(w, "unexpected upstream websocket dial", http.StatusBadRequest)
			return
		}
		turn := httpPosts.Add(1)
		writeAdaptiveBridgeSSEResponse(w, fmt.Sprintf("resp_bridge_turn_%d", turn))
	}))
	defer upstream.Close()

	harness := newOpenAIWSPassthroughHandlerHarnessWithKey(
		t,
		upstream.URL,
		http.Header{"Session-Id": {"adaptive-mixed-pool"}},
		map[string]string{
			service.SettingKeyCyberSessionBlockEnabled:   "false",
			service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeAuto,
		},
		nil,
		func(k *service.APIKey) { k.AllowLongContext = true },
		func(account *service.Account, cfg *config.Config, _ *service.HTTPUpstream, _ *service.AccountRepository) {
			cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
			account.Extra = map[string]any{
				"openai_apikey_responses_websockets_v2_enabled": false,
				"openai_apikey_responses_websockets_v2_mode":    service.OpenAIWSIngressModeOff,
			}
		},
	)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	require.NoError(t, harness.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"input":"hello"}`)))
	require.Equal(t, "resp_bridge_turn_1", readCompletedWSResponseID(t, ctx, harness.clientConn))

	require.NoError(t, harness.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"previous_response_id":"resp_bridge_turn_1","input":"follow up"}`)))
	require.Equal(t, "resp_bridge_turn_2", readCompletedWSResponseID(t, ctx, harness.clientConn))

	require.Zero(t, wsHandshakes.Load())
	require.EqualValues(t, 2, httpPosts.Load())
}

func TestOpenAIWSAdaptiveIngress_CtxPoolHandshakeRejectedFallsBackInPlaceAndCoolsDown(t *testing.T) {
	for _, status := range []int{http.StatusUpgradeRequired, http.StatusBadGateway} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			var wsHandshakes atomic.Int32
			var httpPosts atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					wsHandshakes.Add(1)
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"error":{"message":"websocket not supported by upstream relay"}}`))
					return
				}
				turn := httpPosts.Add(1)
				writeAdaptiveBridgeSSEResponse(w, fmt.Sprintf("resp_ctxpool_fallback_%d", turn))
			}))
			defer upstream.Close()

			harness := newOpenAIWSPassthroughHandlerHarnessWithKey(
				t,
				upstream.URL,
				http.Header{"Session-Id": {"adaptive-ctxpool-fallback"}},
				map[string]string{
					service.SettingKeyCyberSessionBlockEnabled:   "false",
					service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeAuto,
				},
				nil,
				func(k *service.APIKey) { k.AllowLongContext = true },
				func(account *service.Account, cfg *config.Config, _ *service.HTTPUpstream, _ *service.AccountRepository) {
					cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = false
					cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
					account.Extra = map[string]any{
						"openai_apikey_responses_websockets_v2_enabled": true,
						"responses_websockets_v2_enabled":               true,
					}
				},
			)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			require.NoError(t, harness.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"input":"turn one"}`)))
			require.Equal(t, "resp_ctxpool_fallback_1", readCompletedWSResponseID(t, ctx, harness.clientConn))

			require.NoError(t, harness.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"previous_response_id":"resp_ctxpool_fallback_1","input":"turn two"}`)))
			require.Equal(t, "resp_ctxpool_fallback_2", readCompletedWSResponseID(t, ctx, harness.clientConn))

			require.EqualValues(t, 1, wsHandshakes.Load(), "first connection should attempt WS handshake once and fall back to HTTP in-place")
			require.EqualValues(t, 2, httpPosts.Load())

			secondConn, resp, err := coderws.Dial(ctx, harness.wsURL, &coderws.DialOptions{
				HTTPHeader: http.Header{"Session-Id": {"adaptive-ctxpool-second"}},
			})
			require.NoError(t, err)
			require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
			defer func() { _ = secondConn.CloseNow() }()

			require.NoError(t, secondConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"input":"second connection"}`)))
			require.Equal(t, "resp_ctxpool_fallback_3", readCompletedWSResponseID(t, ctx, secondConn))

			require.EqualValues(t, 1, wsHandshakes.Load(), "cooldown must skip upstream WS dial on subsequent connections")
			require.EqualValues(t, 3, httpPosts.Load())
		})
	}
}

func TestOpenAIWSAdaptiveIngress_PassthroughHandshakeRejectedFallsBackInPlaceAndCoolsDown(t *testing.T) {
	for _, status := range []int{http.StatusUpgradeRequired, http.StatusNotFound} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			var wsHandshakes atomic.Int32
			var httpPosts atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					wsHandshakes.Add(1)
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"error":{"message":"websocket endpoint unavailable"}}`))
					return
				}
				turn := httpPosts.Add(1)
				writeAdaptiveBridgeSSEResponse(w, fmt.Sprintf("resp_passthrough_fallback_%d", turn))
			}))
			defer upstream.Close()

			harness := newOpenAIWSPassthroughHandlerHarnessWithKey(
				t,
				upstream.URL,
				http.Header{"Session-Id": {"adaptive-passthrough-fallback"}},
				map[string]string{
					service.SettingKeyCyberSessionBlockEnabled:   "false",
					service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeAuto,
				},
				nil,
				nil,
				func(account *service.Account, cfg *config.Config, _ *service.HTTPUpstream, _ *service.AccountRepository) {
					cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
					cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
					account.Extra = map[string]any{
						"openai_apikey_responses_websockets_v2_enabled": true,
						"openai_apikey_responses_websockets_v2_mode":    service.OpenAIWSIngressModePassthrough,
					}
				},
			)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			require.NoError(t, harness.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"input":"hello passthrough"}`)))
			require.Equal(t, "resp_passthrough_fallback_1", readCompletedWSResponseID(t, ctx, harness.clientConn))
			require.EqualValues(t, 1, wsHandshakes.Load())
			require.EqualValues(t, 1, httpPosts.Load())

			secondConn, resp, err := coderws.Dial(ctx, harness.wsURL, &coderws.DialOptions{
				HTTPHeader: http.Header{"Session-Id": {"adaptive-passthrough-second"}},
			})
			require.NoError(t, err)
			require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
			defer func() { _ = secondConn.CloseNow() }()

			require.NoError(t, secondConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"input":"second passthrough"}`)))
			require.Equal(t, "resp_passthrough_fallback_2", readCompletedWSResponseID(t, ctx, secondConn))
			require.EqualValues(t, 1, wsHandshakes.Load(), "cooldown must prevent repeated passthrough WS dial")
			require.EqualValues(t, 2, httpPosts.Load())
		})
	}
}

func TestOpenAIWSAdaptiveIngress_Credential401AndQuota429FailoverInsteadOfSameAccountHTTP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{
			name:   "credential_401",
			status: http.StatusUnauthorized,
			body:   `{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"Incorrect API key provided"}}`,
		},
		{
			name:   "quota_429",
			status: http.StatusTooManyRequests,
			body:   `{"error":{"type":"insufficient_quota","code":"insufficient_quota","message":"You exceeded your current quota"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var primaryWSHandshakes atomic.Int32
			var primaryHTTPPosts atomic.Int32
			var backupHTTPPosts atomic.Int32

			primaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					primaryWSHandshakes.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
					return
				}
				primaryHTTPPosts.Add(1)
				http.Error(w, "must not downgrade auth/quota failure to same-account HTTP", http.StatusInternalServerError)
			}))
			defer primaryServer.Close()

			backupServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				backupHTTPPosts.Add(1)
				writeAdaptiveBridgeSSEResponse(w, "resp_healthy_backup")
			}))
			defer backupServer.Close()

			harness := newOpenAIWSPassthroughHandlerHarnessWithKey(
				t,
				primaryServer.URL,
				http.Header{"Session-Id": {"adaptive-failover-" + tc.name}},
				map[string]string{
					service.SettingKeyCyberSessionBlockEnabled:   "false",
					service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeAuto,
				},
				nil,
				nil,
				func(primary *service.Account, cfg *config.Config, _ *service.HTTPUpstream, accountRepo *service.AccountRepository) {
					cfg.Gateway.MaxAccountSwitches = 2
					cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
					primary.ID = 9910
					primary.Priority = 1
					primary.Credentials = map[string]any{"api_key": "sk-bad", "base_url": primaryServer.URL}
					primary.Extra = map[string]any{
						"openai_apikey_responses_websockets_v2_enabled": true,
						"openai_apikey_responses_websockets_v2_mode":    service.OpenAIWSIngressModePassthrough,
					}
					backup := service.Account{
						ID:          9911,
						Name:        "healthy-http-backup",
						Platform:    service.PlatformOpenAI,
						Type:        service.AccountTypeAPIKey,
						Status:      service.StatusActive,
						Schedulable: true,
						Priority:    2,
						Concurrency: 2,
						GroupIDs:    append([]int64(nil), primary.GroupIDs...),
						Credentials: map[string]any{"api_key": "sk-good", "base_url": backupServer.URL},
						Extra: map[string]any{
							"openai_apikey_responses_websockets_v2_enabled": false,
							"openai_apikey_responses_websockets_v2_mode":    service.OpenAIWSIngressModeOff,
						},
					}
					*accountRepo = &adaptiveFailoverAccountRepoStub{
						openAIWSFailoverHandlerAccountRepoStub: &openAIWSFailoverHandlerAccountRepoStub{
							accounts: []service.Account{*primary, backup},
						},
					}
				},
			)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			require.NoError(t, harness.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"input":"failover test"}`)))
			require.Equal(t, "resp_healthy_backup", readCompletedWSResponseID(t, ctx, harness.clientConn))

			require.EqualValues(t, 1, primaryWSHandshakes.Load())
			require.Zero(t, primaryHTTPPosts.Load(), "explicit credential/quota rejection must never fall back to HTTP on the broken account")
			require.EqualValues(t, 1, backupHTTPPosts.Load(), "request must fail over to healthy HTTP backup without client disconnect")
		})
	}
}
