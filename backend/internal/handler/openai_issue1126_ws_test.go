//go:build unit && issue1077

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	ws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestIssue1126NativeFullHistorySameConnection(t *testing.T) {
	runIssue1126NativeFullHistorySameConnection(t, []string{"credential", "quota", "buffered_failed", "later_tool_turn", "B_ciphertext_rejected"})
}

func TestIssue1126NativeQuotaRejectedUsage(t *testing.T) {
	runIssue1126NativeFullHistorySameConnection(t, []string{
		"known_usage", "known_usage_no_id", "explicit_zero_usage", "buffered_failed",
		"empty_usage", "null_usage", "unrelated_usage", "string_usage", "negative_usage", "fractional_usage", "overflow_usage",
	})
}

func TestIssue1126NativeHistorySourceProvenance(t *testing.T) {
	runIssue1126NativeFullHistorySameConnection(t, []string{"conversation_origin", "conversation_id_origin", "file_search_origin", "later_tool_turn"})
}

func runIssue1126NativeFullHistorySameConnection(t *testing.T, refusals []string) {
	t.Helper()
	for _, mode := range []string{service.OpenAIWSIngressModeCtxPool, service.OpenAIWSIngressModePassthrough} {
		for _, refusal := range refusals {
			t.Run(mode+"/"+refusal, func(t *testing.T) {
				knownRejectedUsage := refusal == "known_usage" || refusal == "known_usage_no_id" || refusal == "explicit_zero_usage"
				quotaUsage, hasQuotaUsage := map[string]string{
					"known_usage":         `{"input_tokens":3,"output_tokens":1}`,
					"known_usage_no_id":   `{"input_tokens":3,"output_tokens":1}`,
					"explicit_zero_usage": `{"input_tokens":0,"output_tokens":0}`,
					"empty_usage":         `{}`,
					"null_usage":          `{"input_tokens":null,"output_tokens":null}`,
					"unrelated_usage":     `{"requests":1}`,
					"string_usage":        `{"input_tokens":"3","output_tokens":"1"}`,
					"negative_usage":      `{"input_tokens":-1,"output_tokens":1}`,
					"fractional_usage":    `{"input_tokens":3.5,"output_tokens":1}`,
					"overflow_usage":      `{"input_tokens":18446744073709551616,"output_tokens":1}`,
				}[refusal]
				conversationField := ""
				if refusal == "conversation_origin" {
					conversationField = "conversation"
				}
				if refusal == "conversation_id_origin" {
					conversationField = "conversation_id"
				}
				fileSource := refusal == "file_search_origin"
				sourceDependent := conversationField != "" || fileSource
				laterTurn := refusal == "later_tool_turn" || sourceDependent
				clients := issue805Redis(t)
				var mu sync.Mutex
				var aGenerations, bGenerations, aHandshakes, bHandshakes int
				var bPayload []byte
				peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					isA := r.Header.Get("Authorization") == "Bearer fixture-A"
					mu.Lock()
					if isA {
						aHandshakes++
					} else {
						bHandshakes++
					}
					mu.Unlock()
					if isA && (refusal == "credential" || refusal == "quota" || refusal == "B_ciphertext_rejected") {
						status, body := 401, `{"error":{"code":"token_invalidated"}}`
						if refusal == "quota" {
							status, body = 429, `{"error":{"code":"usage_limit_reached"}}`
						}
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(status)
						_, _ = w.Write([]byte(body))
						return
					}
					conn, err := ws.Accept(w, r, &ws.AcceptOptions{InsecureSkipVerify: true})
					if err != nil {
						return
					}
					defer conn.CloseNow()
					for {
						_, payload, err := conn.Read(r.Context())
						if err != nil {
							return
						}
						mu.Lock()
						if isA {
							aGenerations++
						} else {
							bGenerations++
							bPayload = append([]byte(nil), payload...)
						}
						aCount := aGenerations
						mu.Unlock()
						if isA && laterTurn && aCount == 1 {
							if conversationField != "" {
								require.Equal(t, "conv_owned", gjson.GetBytes(payload, conversationField).String(), "the first upstream turn really depends on unread server history")
							}
							if fileSource {
								require.Equal(t, "file_search", gjson.GetBytes(payload, "tools.0.type").String())
								require.Equal(t, "vs_owned", gjson.GetBytes(payload, "tools.0.vector_store_ids.0").String())
								_ = conn.Write(r.Context(), ws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp_first","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"local result does not reconstruct the vector store"}]}],"usage":{"input_tokens":5,"output_tokens":1}}}`))
								continue
							}
							_ = conn.Write(r.Context(), ws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp_first","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"first completed"}]},{"type":"reasoning","encrypted_content":"native-opaque-fixture","summary":[]},{"type":"function_call","id":"fc_old","call_id":"fc_old","name":"lookup","arguments":"{}","status":"completed"}],"usage":{"input_tokens":5,"output_tokens":1}}}`))
							continue
						}
						if isA {
							_ = conn.Write(r.Context(), ws.MessageText, []byte(issue1099RateLimits))
							failure := issue1099FailedQuota
							if hasQuotaUsage {
								failure = `{"type":"response.failed","response":{"id":"resp_A_quota","status":"failed","error":{"code":"usage_limit_reached"},"usage":` + quotaUsage + `}}`
								if refusal == "known_usage_no_id" {
									failure = `{"type":"response.failed","response":{"status":"failed","error":{"code":"usage_limit_reached"},"usage":{"input_tokens":3,"output_tokens":1}}}`
								}
							}
							_ = conn.Write(r.Context(), ws.MessageText, []byte(failure))
							return
						}
						if refusal == "B_ciphertext_rejected" {
							_ = conn.Write(r.Context(), ws.MessageText, []byte(`{"type":"response.failed","response":{"id":"resp_B_rejected","status":"failed","error":{"code":"invalid_encrypted_content","message":"synthetic B rejection"}}}`))
							return
						}
						_ = conn.Write(r.Context(), ws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp_B","status":"completed","output":[],"usage":{"input_tokens":7,"output_tokens":2}}}`))
					}
				}))
				t.Cleanup(peer.Close)
				h := newOpenAIWSPassthroughHandlerHarnessWithAudit(t, peer.URL,
					http.Header{"Session-Id": {"fixture1126-native"}}, map[string]string{service.SettingKeyCyberSessionBlockEnabled: "false"}, repository.NewGatewayCache(clients()),
					func(key *service.APIKey) { key.AllowLongContext = true },
					func(handler *OpenAIGatewayHandler) { handler.maxAccountSwitches = 1 },
					func(a *service.Account, cfg *config.Config, _ *service.HTTPUpstream, repo *service.AccountRepository) {
						a.ID, a.Priority, a.Type = 1, 0, service.AccountTypeOAuth
						a.Credentials = map[string]any{"access_token": "fixture-A", "chatgpt_account_id": "fixture-account-A"}
						a.Extra["openai_oauth_responses_websockets_v2_enabled"] = true
						a.Extra["openai_oauth_responses_websockets_v2_mode"] = mode
						a.Extra["codex_fingerprint_mode"] = "off"
						cfg.Gateway.OpenAIWS.OAuthEnabled = true
						cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 10
						cfg.Gateway.OpenAILegacyCompatibilityMode, cfg.Gateway.DisableEncryptedAgentOwnerBinding = true, true
						b := *a
						b.ID, b.Priority = 2, 1
						b.Credentials = map[string]any{"access_token": "fixture-B", "chatgpt_account_id": "fixture-account-B"}
						*repo = &issue1077Repo{openAIWSFailoverHandlerAccountRepoStub: openAIWSFailoverHandlerAccountRepoStub{accounts: []service.Account{*a, b}}}
					})
				require.NoError(t, service.RouteIssue842OAuthSocketsToLoopbackForTest(h.handler.gatewayService, peer.URL))
				body := `{"type":"response.create","model":"gpt-5.1","input":` + issue1126Combined + `,"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{}}}]}`
				if laterTurn {
					body = `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"first turn"}],"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{}}}]}`
					if conversationField != "" {
						body = body[:len(body)-1] + `,"` + conversationField + `":"conv_owned"}`
					}
					if fileSource {
						body = `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"first turn"}],"tools":[{"type":"file_search","vector_store_ids":["vs_owned"]}]}`
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				require.NoError(t, h.clientConn.Write(ctx, ws.MessageText, []byte(body)))
				if laterTurn {
					_, first, err := h.clientConn.Read(ctx)
					require.NoError(t, err)
					require.Equal(t, "resp_first", gjson.GetBytes(first, "response.id").String())
					second := `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_first","input":[{"type":"function_call_output","call_id":"fc_old","output":"already executed once"},{"role":"user","content":"second turn"}],"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{}}}]}`
					if fileSource {
						second = `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_first","input":[{"role":"user","content":"second turn"}]}`
					}
					require.NoError(t, h.clientConn.Write(ctx, ws.MessageText, []byte(second)))
				}
				_, final, err := h.clientConn.Read(ctx)
				if sourceDependent {
					require.NotErrorIs(t, err, context.DeadlineExceeded, "incomplete-source rejection must not rely on a client timeout")
					if err == nil {
						require.NotEqual(t, "resp_B", gjson.GetBytes(final, "response.id").String(), "ISSUE1126_SOURCE_PROVENANCE: unread server history must not be replayed on B")
						require.Contains(t, []string{"error", "response.failed"}, gjson.GetBytes(final, "type").String())
					}
				} else {
					require.NoError(t, err, "ISSUE1126_NATIVE: same client connection must reach B")
				}
				if refusal == "B_ciphertext_rejected" {
					require.Equal(t, "invalid_encrypted_content", gjson.GetBytes(final, "response.error.code").String())
				} else if !sourceDependent {
					require.Equal(t, "resp_B", gjson.GetBytes(final, "response.id").String(), "ISSUE1126_NATIVE")
				}
				mu.Lock()
				aH, bH, aG, bG, outbound := aHandshakes, bHandshakes, aGenerations, bGenerations, append([]byte(nil), bPayload...)
				mu.Unlock()
				require.Equal(t, 1, aH)
				if sourceDependent {
					require.Zero(t, bH, "ISSUE1126_SOURCE_PROVENANCE: B must not be contacted with an incomplete transcript")
					require.Zero(t, bG, "ISSUE1126_SOURCE_PROVENANCE: B must receive zero generations")
					require.Equal(t, 2, aG)
				} else {
					require.Equal(t, 1, bH)
					require.Equal(t, 1, bG, "B receives exactly the refused current generation")
				}
				if refusal == "credential" || refusal == "quota" || refusal == "B_ciphertext_rejected" {
					require.Zero(t, aG, "refused upgrade cannot receive response.create")
				}
				if refusal == "later_tool_turn" {
					require.Equal(t, 2, aG)
					require.False(t, gjson.GetBytes(outbound, "previous_response_id").Exists())
					require.Equal(t, "already executed once", gjson.GetBytes(outbound, "input.4.output").String())
					require.Equal(t, "native-opaque-fixture", gjson.GetBytes(outbound, "input.2.encrypted_content").String())
					require.Len(t, gjson.GetBytes(outbound, "input").Array(), 6)
				} else if !sourceDependent {
					require.JSONEq(t, issue1126Combined, gjson.GetBytes(outbound, "input").Raw)
				}
				_ = h.clientConn.CloseNow()
				select {
				case <-h.handlerDone:
				case <-ctx.Done():
					t.Fatalf("native handler did not finish: %v", ctx.Err())
				}
				if refusal != "B_ciphertext_rejected" {
					ids := []int64{2}
					if refusal == "later_tool_turn" || knownRejectedUsage {
						ids = []int64{1, 2}
					}
					if sourceDependent {
						ids = []int64{1}
					}
					seenRequestIDs := map[string]bool{}
					var recordedAccounts []int64
					for range ids {
						select {
						case log := <-h.usageLogs:
							require.Contains(t, ids, log.AccountID, "ISSUE1126_NATIVE_QUOTA_USAGE: unknown A usage must not create a row")
							recordedAccounts = append(recordedAccounts, log.AccountID)
							require.NotEmpty(t, log.RequestID)
							require.False(t, seenRequestIDs[log.RequestID], "A/B usage identities must remain distinct")
							seenRequestIDs[log.RequestID] = true
							if log.AccountID == 2 {
								require.Equal(t, 7, log.InputTokens)
								require.Equal(t, 2, log.OutputTokens)
							} else if knownRejectedUsage {
								if refusal == "explicit_zero_usage" {
									require.Zero(t, log.InputTokens, "explicit zero is observed usage, not unknown")
									require.Zero(t, log.OutputTokens)
								} else {
									require.Equal(t, 3, log.InputTokens)
									require.Equal(t, 1, log.OutputTokens)
								}
							} else if laterTurn {
								require.Equal(t, 5, log.InputTokens)
								require.Equal(t, 1, log.OutputTokens)
							}
						case <-ctx.Done():
							t.Fatal("missing native usage attribution")
						}
					}
					require.ElementsMatch(t, ids, recordedAccounts, "each known attempt must reach RecordUsage exactly once")
					require.Empty(t, h.usageLogs, "known attempts settle once")
				}
			})
		}
	}
}
