//go:build unit && issue1077

package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Mirror the durable SetError transition used by scheduler snapshots. Observe
// runtime blocks separately and delegate them to the real gateway: scheduling
// deliberately clears local blocks when an active snapshot has no cooldown.
type issue1126CredentialStatusRepo struct {
	openAIWSFailoverHandlerAccountRepoStub
	mu            sync.Mutex
	gateway       *service.OpenAIGatewayService
	status        string
	message       string
	errors        []int64
	temps         []int64
	invalidations []int64
	runtimeBlocks []int64
}

func (r *issue1126CredentialStatusRepo) SetError(_ context.Context, id int64, message string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status, r.message = service.StatusError, message
	r.errors = append(r.errors, id)
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			r.accounts[i].Status, r.accounts[i].ErrorMessage = service.StatusError, message
		}
	}
	return nil
}

func (r *issue1126CredentialStatusRepo) BlockAccountScheduling(account *service.Account, until time.Time, reason string) {
	r.mu.Lock()
	r.runtimeBlocks = append(r.runtimeBlocks, account.ID)
	gateway := r.gateway
	r.mu.Unlock()
	gateway.BlockAccountScheduling(account, until, reason)
}

func (r *issue1126CredentialStatusRepo) ClearAccountSchedulingBlock(accountID int64) {
	r.mu.Lock()
	gateway := r.gateway
	r.mu.Unlock()
	gateway.ClearAccountSchedulingBlock(accountID)
}

func (r *issue1126CredentialStatusRepo) SetTempUnschedulable(_ context.Context, id int64, _ time.Time, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.temps = append(r.temps, id)
	return nil
}

func (r *issue1126CredentialStatusRepo) InvalidateToken(_ context.Context, account *service.Account) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.invalidations = append(r.invalidations, account.ID)
	return nil
}

func (r *issue1126CredentialStatusRepo) UpdateExtra(context.Context, int64, map[string]any) error {
	return nil
}

func (r *issue1126CredentialStatusRepo) UpdateSessionWindow(context.Context, int64, *time.Time, *time.Time, string) error {
	return nil
}

func TestIssue1126CredentialStatusHandshakeEntrances(t *testing.T) {
	for _, mode := range []string{"http_acceleration", service.OpenAIWSIngressModeCtxPool, service.OpenAIWSIngressModePassthrough} {
		for _, code := range []string{"invalid_credentials", "credential_invalid", "invalid_api_key", "api_key_disabled"} {
			for _, refresh := range []bool{true, false} {
				name := "with_refresh"
				if !refresh {
					name = "without_refresh"
				}
				t.Run(mode+"/"+code+"/"+name, func(t *testing.T) {
					clients := issue805Redis(t)
					var handshakes atomic.Int32
					peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						handshakes.Add(1)
						require.Equal(t, "websocket", strings.ToLower(r.Header.Get("Upgrade")))
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusUnauthorized)
						_, _ = fmt.Fprintf(w, `{"error":{"type":"authentication_error","code":%q}}`, code)
					}))
					t.Cleanup(peer.Close)
					var repo *issue1126CredentialStatusRepo
					h := newOpenAIWSPassthroughHandlerHarnessWithAudit(t, peer.URL,
						http.Header{"Session-Id": {"issue1126-credential-status"}}, map[string]string{service.SettingKeyCyberSessionBlockEnabled: "false"}, repository.NewGatewayCache(clients()),
						func(key *service.APIKey) { key.AllowLongContext = true },
						func(handler *OpenAIGatewayHandler) { handler.maxAccountSwitches = 1 },
						func(a *service.Account, cfg *config.Config, upstream *service.HTTPUpstream, accountRepo *service.AccountRepository) {
							a.ID, a.Type = 1, service.AccountTypeOAuth
							a.Credentials = map[string]any{"access_token": "fixture-A", "chatgpt_account_id": "fixture-account-A"}
							if refresh {
								a.Credentials["refresh_token"] = "fixture-refresh"
							}
							a.Extra["openai_oauth_responses_websockets_v2_enabled"] = true
							a.Extra["openai_oauth_ws_sse_acceleration"] = true
							a.Extra["codex_fingerprint_mode"] = "off"
							ingressMode := mode
							if mode == "http_acceleration" {
								ingressMode = service.OpenAIWSIngressModeCtxPool
							}
							a.Extra["openai_oauth_responses_websockets_v2_mode"] = ingressMode
							cfg.Gateway.OpenAIWS.OAuthEnabled = true
							cfg.Gateway.OpenAILegacyCompatibilityMode, cfg.Gateway.DisableEncryptedAgentOwnerBinding = true, true
							*upstream = &incompleteRegionalHTTP{} // Reject HTTP fallback and all external traffic.
							repo = &issue1126CredentialStatusRepo{status: service.StatusActive}
							repo.accounts = []service.Account{*a}
							*accountRepo = repo
						})
					repo.mu.Lock()
					repo.gateway = h.handler.gatewayService
					repo.mu.Unlock()
					require.NoError(t, service.RouteIssue842OAuthSocketsToLoopbackForTest(h.handler.gatewayService, peer.URL))
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					defer cancel()
					groupID := repo.accounts[0].GroupIDs[0]
					initial, err := h.handler.gatewayService.SelectAccountForModelWithExclusions(ctx, &groupID, "new-credential-status-request", "gpt-5.1", nil)
					require.NoError(t, err)
					require.NotNil(t, initial)
					require.Equal(t, int64(1), initial.ID, "the same account is eligible before the refusal")
					repo.mu.Lock()
					initialBlocks := len(repo.runtimeBlocks)
					repo.mu.Unlock()
					require.Zero(t, initialBlocks, "selection starts without a runtime block")
					if mode == "http_acceleration" {
						_ = h.clientConn.CloseNow()
						select {
						case <-h.handlerDone:
						case <-ctx.Done():
							t.Fatal("idle native fixture did not finish")
						}
						c, _ := gin.CreateTestContext(httptest.NewRecorder())
						c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", nil)
						service.SetOpenAIClientTransport(c, service.OpenAIClientTransportHTTP)
						_, err := h.handler.gatewayService.Forward(ctx, c, initial, []byte(`{"model":"gpt-5.1","stream":true,"input":`+issue1126Combined+`}`))
						require.Error(t, err)
					} else {
						err := h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":`+issue1126Combined+`}`))
						require.NoError(t, err)
						_, _, _ = h.clientConn.Read(ctx)
						_ = h.clientConn.CloseNow()
						select {
						case <-h.handlerDone:
						case <-ctx.Done():
							t.Fatal("credential failure did not finish the native handler")
						}
					}
					require.EqualValues(t, 1, handshakes.Load(), "one refused handshake, zero response.create frames")
					repo.mu.Lock()
					status, message := repo.status, repo.message
					errors, temps, invalidations := append([]int64(nil), repo.errors...), append([]int64(nil), repo.temps...), append([]int64(nil), repo.invalidations...)
					runtimeBlocks := append([]int64(nil), repo.runtimeBlocks...)
					repo.mu.Unlock()
					require.Equal(t, service.StatusError, status, "ISSUE1126_CREDENTIAL_VISIBLE_ERROR")
					require.NotEmpty(t, message)
					require.Equal(t, []int64{1}, errors, "credential state changes once")
					require.Empty(t, temps, "explicit credential rejection is not temporary auth recovery")
					require.Equal(t, []int64{1}, invalidations, "token cache invalidates once")
					require.NotEmpty(t, runtimeBlocks, "trusted refusal must publish a runtime scheduling block")
					for _, accountID := range runtimeBlocks {
						require.Equal(t, int64(1), accountID, "only the rejected credential owner is runtime-blocked")
					}
					require.True(t, repo.accounts[0].Schedulable, "retain the administrator's switch")
					persisted, err := repo.GetByID(ctx, 1)
					require.NoError(t, err)
					require.NotNil(t, persisted)
					require.Equal(t, service.StatusError, persisted.Status)
					require.Equal(t, message, persisted.ErrorMessage)
					require.False(t, persisted.IsSchedulable(), "the persisted error excludes new requests")
					selected, err := h.handler.gatewayService.SelectAccountForModelWithExclusions(ctx, &groupID, "new-credential-status-request", "gpt-5.1", nil)
					require.Error(t, err)
					require.ErrorIs(t, err, service.ErrNoAvailableAccounts)
					require.Nil(t, selected, "a new selection excludes the persisted credential error")
				})
			}
		}
	}
}
