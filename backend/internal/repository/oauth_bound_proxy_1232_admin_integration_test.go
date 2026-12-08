//go:build integration

package repository_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Pause the existing final priority phase, after initial policy/version checks
// and before the real egress fence. The mutation uses the management handler
// and durable repository; no fence or request builder is substituted.
type issue1232FinalSendContext struct {
	context.Context
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (c *issue1232FinalSendContext) Value(key any) any {
	typ := reflect.TypeOf(key)
	if typ != nil && typ.PkgPath() == "github.com/Wei-Shaw/sub2api/internal/service" && typ.Name() == "priorityLatencyTurnKey" {
		c.once.Do(func() { close(c.entered); <-c.release })
	}
	return c.Context.Value(key)
}

type issue1232AdminUpstream struct {
	target  string
	mu      sync.Mutex
	proxies []string
	ids     []int64
}

func (u *issue1232AdminUpstream) Do(r *http.Request, proxy string, id int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.proxies = append(u.proxies, proxy)
	u.ids = append(u.ids, id)
	u.mu.Unlock()
	clone := r.Clone(r.Context())
	target := *r.URL
	target.Scheme, target.Host = "http", u.target
	clone.URL, clone.Host = &target, ""
	return http.DefaultClient.Do(clone)
}

func (u *issue1232AdminUpstream) DoWithTLS(r *http.Request, p string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, id, n)
}

func TestIssue1232AdminTestUsesSelectedGrantAndFinalFence(t *testing.T) {
	for _, action := range []string{"selected", "unauthorized", "disabled_before", "revoked_before", "disable_before_send", "revoke_before_send", "revision_before_send"} {
		t.Run(action, func(t *testing.T) {
			f := newConnectionHTTPFixture(t)
			ctx := context.Background()
			client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, f.db)))
			proxyRepo := repository.NewProxyRepository(client, f.db)
			proxy := &service.Proxy{Name: "synthetic fixed admin exit", Protocol: "http", Host: "8.8.8.8", Port: 8080, Status: service.StatusActive, FallbackMode: service.FallbackModeNone}
			require.NoError(t, proxyRepo.Create(ctx, proxy))
			t.Cleanup(func() {
				_, _ = f.db.Exec(`UPDATE accounts SET proxy_id=NULL WHERE id=$1`, f.accountID)
				_, _ = f.db.Exec(`DELETE FROM proxies WHERE id=$1`, proxy.ID)
			})
			_, err := f.db.Exec(`UPDATE accounts SET proxy_id=$2,extra=COALESCE(extra,'{}'::jsonb) || '{"oauth_initial_proxy_required":true}'::jsonb WHERE id=$1`, f.accountID, proxy.ID)
			require.NoError(t, err)
			grant := connectionResponse(t, f.request("POST", "", `{"kind":"codex","label":"synthetic selected T1"}`))
			raw, err := json.Marshal(map[string]any{
				"_connection_id": grant.ID, "_account_id": strconv.FormatInt(f.accountID, 10), "_connection_kind": "codex", "_connection_subject": grant.Subject,
				"access_token": "synthetic-selected-T1", "expires_at": strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10),
			})
			require.NoError(t, err)
			grant.CredentialsCiphertext, err = f.encryptor.Encrypt(string(raw))
			require.NoError(t, err)
			grant.Status, grant.RefreshState = "active", "idle"
			grant.Capabilities = []string{"responses", "chat_completions", "responses_compact"}
			changed, err := f.repo.CASAuthConnection(ctx, grant, grant.Revision)
			require.NoError(t, err)
			require.True(t, changed)
			rows, err := f.repo.ListAuthConnections(ctx, f.accountID)
			require.NoError(t, err)
			grant = connectionResponse(t, f.request("PATCH", "/"+grant.ID, fmt.Sprintf(`{"action":"select","revision":%d}`, rows[0].Revision)))
			mutate := func() {
				switch action {
				case "disabled_before", "disable_before_send":
					connectionResponse(t, f.request("PATCH", "/"+grant.ID, fmt.Sprintf(`{"action":"disable","revision":%d}`, grant.Revision)))
				case "revoked_before", "revoke_before_send":
					// No remote proxy is configured in connectionDBReader. Local
					// revocation persists first; remote revocation returns false.
					revoked := f.request("POST", "/"+grant.ID+"/revoke", fmt.Sprintf(`{"revision":%d}`, grant.Revision))
					require.Equal(t, 200, revoked.Code, revoked.Body.String())
				case "revision_before_send":
					current, e := f.repo.ListAuthConnections(ctx, f.accountID)
					require.NoError(t, e)
					current[0].Label = "concurrent revision"
					ok, e := f.repo.CASAuthConnection(ctx, current[0], current[0].Revision)
					require.NoError(t, e)
					require.True(t, ok)
				}
			}
			var observedMu sync.Mutex
			var observed []string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				observedMu.Lock()
				observed = append(observed, r.Header.Get("Authorization"))
				observedMu.Unlock()
				if action == "unauthorized" {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":{"message":"synthetic rejection"}}`))
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_admin_synthetic\",\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
			}))
			defer upstream.Close()
			transport := &issue1232AdminUpstream{target: strings.TrimPrefix(upstream.URL, "http://")}
			cfg := &config.Config{}
			gateway := service.NewOpenAIGatewayService(f.accounts, nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, transport, nil, nil, nil, nil, nil, nil, nil, nil, service.WithOpenAIAuthConnections(f.svc))
			t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
			t.Cleanup(gateway.CloseOpenAIWSPool)
			tests := service.NewAccountTestService(f.accounts, nil, nil, nil, nil, transport, cfg, nil)
			tests.SetOpenAIGatewayService(gateway)
			h := admin.NewAccountHandler(nil, nil, nil, nil, nil, nil, nil, nil, tests, nil, nil, nil, nil, nil)
			router := gin.New()
			router.POST("/api/v1/admin/accounts/:id/test", h.Test)
			if strings.HasSuffix(action, "_before") {
				mutate()
			}
			var barrier *issue1232FinalSendContext
			if strings.HasSuffix(action, "_before_send") {
				barrier = &issue1232FinalSendContext{Context: ctx, entered: make(chan struct{}), release: make(chan struct{})}
				ctx = barrier
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/admin/accounts/%d/test", f.accountID), strings.NewReader(`{"model_id":"gpt-6-astra"}`)).WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			done := make(chan struct{})
			go func() { defer close(done); router.ServeHTTP(rec, req) }()
			if barrier != nil {
				var release sync.Once
				t.Cleanup(func() { release.Do(func() { close(barrier.release) }) })
				select {
				case <-barrier.entered:
					mutate()
					release.Do(func() { close(barrier.release) })
				case <-done:
					t.Fatalf("admin request did not reach final send phase: %s", rec.Body.String())
				case <-time.After(5 * time.Second):
					t.Fatal("admin request never reached final send barrier")
				}
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("admin test did not finish")
			}
			observedMu.Lock()
			defer observedMu.Unlock()
			transport.mu.Lock()
			defer transport.mu.Unlock()
			if action == "selected" || action == "unauthorized" {
				require.Equal(t, []string{"Bearer synthetic-selected-T1"}, observed, "the selected UUID must map to T1, never the retained parent T0")
				require.Equal(t, []string{proxy.URL()}, transport.proxies)
				require.Equal(t, []int64{f.accountID}, transport.ids)
				if action == "selected" {
					require.Contains(t, rec.Body.String(), `"success":true`)
				} else {
					require.Contains(t, rec.Body.String(), "401")
				}
			} else {
				require.Empty(t, observed)
				require.Empty(t, transport.proxies, "revocation/version change must reject BEFORE any network send")
				require.Contains(t, rec.Body.String(), `"type":"error"`)
			}
			parent, err := f.accounts.GetByID(context.Background(), f.accountID)
			require.NoError(t, err)
			require.Equal(t, "synthetic-legacy-token", parent.GetCredential("access_token"))
			require.Equal(t, service.StatusActive, parent.Status, "a connection-only 401 must not poison the parent account")
		})
	}
}
