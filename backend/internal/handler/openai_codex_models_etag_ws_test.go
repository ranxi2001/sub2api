package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type codexMetadataHandlerAccountRepo struct {
	codexModelsFailoverAccountRepo
}

func (r *codexMetadataHandlerAccountRepo) GetOpenAITurnAdmission(ctx context.Context, id int64) (*service.Account, *service.Account, error) {
	account, err := r.GetByID(ctx, id)
	return account, nil, err
}

// Exercise GET /models -> source ETag -> group mapping -> real WS output for
// both forwarders. The only network peer is the synthetic upstream below.
func TestCodexModelsUserFilteredETagOverWebSocket(t *testing.T) {
	for modeIndex, mode := range []string{service.OpenAIWSIngressModeCtxPool, service.OpenAIWSIngressModePassthrough} {
		t.Run(mode, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			var catalogs, generations atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/models") {
					catalogs.Add(1)
					w.Header().Set("ETag", `"fixture-source-catalog"`)
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-6.1-sol"},{"slug":"gpt-6-luna"}]}`)
					return
				}
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.CloseNow() }()
				for {
					ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
					_, _, err := conn.Read(ctx)
					if err != nil {
						cancel()
						return
					}
					n := generations.Add(1)
					err = conn.Write(ctx, coderws.MessageText, []byte(`{"type":"codex.response.metadata","headers":{"x-models-etag":"\"fixture-source-catalog\"","x-fixture-other":"kept"}}`))
					if err == nil {
						err = conn.Write(ctx, coderws.MessageText, []byte(fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_catalog_%d","model":"gpt-6.1-sol","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`, n)))
					}
					cancel()
					if err != nil {
						return
					}
				}
			}))
			defer upstream.Close()

			groupID := int64(1147200 + modeIndex*10)
			otherGroupID := groupID + 1
			group := &service.Group{ID: groupID, Platform: service.PlatformOpenAI}
			otherGroup := &service.Group{ID: otherGroupID, Platform: service.PlatformOpenAI}
			key := func(id int64, group *service.Group, denied ...string) *service.APIKey {
				return &service.APIKey{ID: id, UserID: id + 100, GroupID: &group.ID, Group: group,
					User: &service.User{ID: id + 100, Status: service.StatusActive, UserGroupDeniedModels: denied}}
			}
			keys := map[string]*service.APIKey{
				"unrestricted": key(11, group), "restricted": key(12, group, "gpt-6-luna"),
				"other-key": key(13, group), "other-group": key(14, otherGroup),
			}
			repo := &codexMetadataHandlerAccountRepo{codexModelsFailoverAccountRepo{accounts: []service.Account{{
				ID: 9951, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
				Status: service.StatusActive, Schedulable: true, Concurrency: 4,
				GroupIDs:    []int64{groupID, otherGroupID},
				Credentials: map[string]any{"api_key": "fixture-upstream", "base_url": upstream.URL},
				Extra:       map[string]any{"openai_apikey_responses_websockets_v2_mode": mode},
			}}}}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Default.RateMultiplier = 1
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 2
			cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 2
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 16)}
			gateway := service.NewOpenAIGatewayService(repo, nil, usage, nil, nil, nil, nil, testutil.NewRedisGatewayCache(t), cfg, nil, nil,
				service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, testutil.NewRealHTTPUpstream(cfg),
				&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			defer gateway.CloseOpenAIWSPool()
			// The registry is process-wide; repeated runs start without a mapping.
			for _, id := range []int64{groupID, otherGroupID} {
				gateway.RecordCodexModelsManifestETag(id, &service.OpenAIModelsResponse{})
				defer gateway.RecordCodexModelsManifestETag(id, &service.OpenAIModelsResponse{})
			}
			slots := &concurrencyCacheMock{acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil }}
			h := &OpenAIGatewayHandler{cfg: cfg, gatewayService: gateway, billingCacheService: billing, apiKeyService: &service.APIKeyService{},
				concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(slots), SSEPingFormatNone, time.Second)}
			done := make(chan struct{}, 1)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				k := keys[c.GetHeader("X-Fixture-Key")]
				if k == nil {
					c.AbortWithStatus(http.StatusUnauthorized)
					return
				}
				c.Set(string(middleware.ContextKeyAPIKey), k)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: k.UserID, Concurrency: 1})
			})
			router.GET("/v1/models", h.CodexModels)
			router.GET("/v1/responses", func(c *gin.Context) {
				defer func() { done <- struct{}{} }()
				h.ResponsesWebSocket(c)
			})
			server := httptest.NewServer(router)
			defer server.Close()
			models := func(principal, etag string, status int) (string, []string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/models", nil)
				require.NoError(t, err)
				req.Header.Set("X-Fixture-Key", principal)
				req.Header.Set("If-None-Match", etag)
				response, err := server.Client().Do(req)
				require.NoError(t, err)
				defer func() { _ = response.Body.Close() }()
				body, err := io.ReadAll(response.Body)
				require.NoError(t, err)
				require.Equal(t, status, response.StatusCode, string(body))
				var slugs []string
				for _, model := range gjson.GetBytes(body, "models").Array() {
					slugs = append(slugs, model.Get("slug").String())
				}
				return response.Header.Get("ETag"), slugs
			}
			metadata := func(principal, model string, denied bool) []byte {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", &coderws.DialOptions{
					HTTPHeader: http.Header{"X-Fixture-Key": []string{principal}},
				})
				require.NoError(t, err)
				defer func() { _ = conn.CloseNow() }()
				require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(fmt.Sprintf(`{"type":"response.create","model":%q,"input":"catalog fixture"}`, model))))
				var received []byte
				for {
					_, event, err := conn.Read(ctx)
					if denied {
						require.Equal(t, coderws.StatusPolicyViolation, coderws.CloseStatus(err))
						break
					}
					require.NoError(t, err)
					typ := gjson.GetBytes(event, "type").String()
					require.NotEqual(t, "error", typ, string(event))
					if typ == "codex.response.metadata" {
						received = append([]byte(nil), event...)
					}
					if typ == "response.completed" {
						require.NotEmpty(t, received, "actual WS boundary must deliver metadata")
						require.Equal(t, "kept", gjson.GetBytes(received, "headers.x-fixture-other").String())
						break
					}
				}
				_ = conn.CloseNow()
				select {
				case <-done:
				case <-ctx.Done():
					t.Fatal("WS handler did not finish")
				}
				return received
			}
			noTag := func(event []byte) {
				t.Helper()
				require.False(t, gjson.GetBytes(event, "headers.x-models-etag").Exists(), string(event))
			}

			etag, slugs := models("restricted", `"fixture-source-catalog"`, http.StatusOK)
			require.Empty(t, etag)
			require.Equal(t, []string{"gpt-6.1-sol"}, slugs)
			noTag(metadata("restricted", "gpt-6.1-sol", false))
			noTag(metadata("unrestricted", "gpt-6.1-sol", false)) // restricted GET must not register a group representation

			etag, slugs = models("unrestricted", "", http.StatusOK)
			require.NotEmpty(t, etag)
			require.ElementsMatch(t, []string{"gpt-6.1-sol", "gpt-6-luna"}, slugs)
			cachedETag, cachedSlugs := models("unrestricted", etag, http.StatusNotModified)
			require.Equal(t, etag, cachedETag)
			require.Empty(t, cachedSlugs)

			filteredETag, slugs := models("restricted", etag, http.StatusOK)
			require.Empty(t, filteredETag, "restricted client cannot validate with another user's group ETag")
			require.Equal(t, []string{"gpt-6.1-sol"}, slugs)
			noTag(metadata("restricted", "gpt-6.1-sol", false))
			event := metadata("other-key", "gpt-6.1-sol", false)
			require.Equal(t, etag, gjson.GetBytes(event, "headers.x-models-etag").String(), "restricted GET must not clear the unrestricted group mapping")
			noTag(metadata("other-group", "gpt-6.1-sol", false))
			metadata("restricted", "gpt-6-luna", true)
			require.Equal(t, int32(5), generations.Load(), "denied model must not reach upstream or replay")
			require.Positive(t, catalogs.Load(), "the mapping must originate from actual model discovery")
		})
	}
}
