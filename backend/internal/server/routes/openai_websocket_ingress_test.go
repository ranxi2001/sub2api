//go:build unit

package routes

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requesttiming"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/serverless"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const ingressTestAuth = "Bearer fixture-key"

func newOpenAIWebSocketIngressRouter(
	t *testing.T,
	settingValues map[string]string,
	accountsList []service.Account,
) (*gin.Engine, *serverlessAdmissionStore, *service.OpenAIGatewayService) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{
		RunMode: config.RunModeSimple,
		Gateway: config.GatewayConfig{
			MaxBodySize:     1 << 20,
			TextMaxBodySize: 1 << 20,
			OpenAIWS: config.GatewayOpenAIWSConfig{
				Enabled:               true,
				OAuthEnabled:          true,
				APIKeyEnabled:         true,
				ResponsesWebsocketsV2: true,
				HTTPBridgeEnabled:     true,
			},
		},
	}
	settings := service.NewSettingService(&unionSettings{values: settingValues}, cfg)
	store := &serverlessAdmissionStore{}
	manager, err := serverless.New(serverless.Runtime{}, nil, store)
	require.NoError(t, err)
	t.Cleanup(manager.Stop)
	settings.Serverless = manager

	fixture := newUnionFixture()
	fixture.key.GroupIDs = []int64{1}
	keys := service.NewAPIKeyService(&unionKeys{key: fixture.key}, nil, fixture.groups, fixture.subs, fixture.rates, nil, cfg)
	accounts := &issue1081SchedulingAccounts{groups: map[int64][]service.Account{1: accountsList}}
	schedulerCfg := &config.Config{RunMode: config.RunModeStandard, Gateway: cfg.Gateway}
	openAI := service.NewOpenAIGatewayService(
		accounts, nil, nil, nil, nil, nil, nil, nil, schedulerCfg,
		nil, nil, nil, nil, nil, &issue1081RoutingUpstream{}, nil, nil, nil, nil, nil, nil, settings, nil,
	)
	t.Cleanup(openAI.CloseOpenAIWSPool)
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	router := gin.New()
	RegisterGatewayRoutes(router, &handler.Handlers{
		Gateway:       &handler.GatewayHandler{},
		OpenAIGateway: handler.NewOpenAIGatewayHandler(openAI, service.NewConcurrencyService(nil), billing, keys, nil, nil, nil, nil, cfg),
		AsyncImage:    handler.NewAsyncImageHandler(nil, nil),
	}, middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg), keys, nil, nil, settings, nil, cfg)
	return router, store, openAI
}

func newIngressFixtureAccount(id int64, wsEnabled bool) service.Account {
	return service.Account{
		ID:          id,
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 2,
		GroupIDs:    []int64{1},
		Credentials: map[string]any{
			"api_key":       "fixture-upstream",
			"model_mapping": map[string]any{"fixture-model": "fixture-model"},
		},
		Extra: map[string]any{
			"openai_responses_supported":                    true,
			"openai_apikey_responses_websockets_v2_enabled": wsEnabled,
		},
	}
}

func checkIngressHandshake(t *testing.T, router http.Handler, path, auth string, wantStatus int) gjson.Result {
	t.Helper()
	srv := httptest.NewServer(router)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	headers := http.Header{}
	if auth != "" {
		headers.Set("Authorization", auth)
	}
	conn, resp, err := websocket.Dial(ctx, srv.URL+path, &websocket.DialOptions{HTTPHeader: headers})
	if conn != nil {
		defer func() { _ = conn.CloseNow() }()
	}
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	require.NotNil(t, resp, "handshake %s: %v", path, err)
	require.Equal(t, wantStatus, resp.StatusCode, "handshake %s: %v", path, err)
	if wantStatus == http.StatusSwitchingProtocols {
		require.NoError(t, err)
		require.NotNil(t, conn)
		return gjson.Result{}
	}
	require.Error(t, err)
	require.Nil(t, conn)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.True(t, gjson.ValidBytes(body), "%s: %s", path, body)
	return gjson.ParseBytes(body)
}

func TestOpenAIWebSocketIngressModes(t *testing.T) {
	for _, path := range []string{"/v1/responses", "/responses", "/backend-api/codex/responses"} {
		t.Run("enabled"+path, func(t *testing.T) {
			router, _, _ := newOpenAIWebSocketIngressRouter(
				t,
				map[string]string{service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeEnabled},
				[]service.Account{newIngressFixtureAccount(101, false)},
			)
			checkIngressHandshake(t, router, path, ingressTestAuth, http.StatusSwitchingProtocols)
		})

		t.Run("disabled"+path, func(t *testing.T) {
			router, store, _ := newOpenAIWebSocketIngressRouter(
				t,
				map[string]string{service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeDisabled},
				[]service.Account{newIngressFixtureAccount(101, true)},
			)
			unauth := checkIngressHandshake(t, router, path, "", http.StatusUnauthorized)
			require.Equal(t, "API_KEY_REQUIRED", unauth.Get("code").String())

			trace := requesttiming.New(time.Now(), 0)
			traced := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				router.ServeHTTP(w, req.WithContext(requesttiming.With(req.Context(), trace)))
			})
			blocked := checkIngressHandshake(t, traced, path, ingressTestAuth, http.StatusUpgradeRequired)
			require.Equal(t, "openai_websocket_ingress_disabled", blocked.Get("error.code").String())
			require.Zero(t, store.reads, "rejection must precede Pod routing")

			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"fixture-model","input":"fixture","stream":false}`))
			req.Header.Set("Authorization", ingressTestAuth)
			req.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			require.Equal(t, "fixture", gjson.GetBytes(recorder.Body.Bytes(), "id").String())
			require.Positive(t, store.reads, "HTTP fallback should reach Pod routing")

			getReq := httptest.NewRequest(http.MethodGet, path, nil)
			getReq.Header.Set("Authorization", ingressTestAuth)
			plain := httptest.NewRecorder()
			router.ServeHTTP(plain, getReq)
			require.Equal(t, http.StatusUpgradeRequired, plain.Code, plain.Body.String())
			require.False(t, gjson.GetBytes(plain.Body.Bytes(), "error.code").Exists())
		})

		t.Run("auto_http_only_pool"+path, func(t *testing.T) {
			router, store, _ := newOpenAIWebSocketIngressRouter(
				t,
				map[string]string{service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeAuto},
				[]service.Account{newIngressFixtureAccount(101, false)},
			)
			blocked := checkIngressHandshake(t, router, path, ingressTestAuth, http.StatusUpgradeRequired)
			require.Equal(t, "openai_websocket_ingress_prefer_http", blocked.Get("error.code").String())
			require.Zero(t, store.reads, "auto pre-check rejection must precede Pod routing")

			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"fixture-model","input":"fixture","stream":false}`))
			req.Header.Set("Authorization", ingressTestAuth)
			req.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		})

		t.Run("auto_ws_capable_pool"+path, func(t *testing.T) {
			router, _, _ := newOpenAIWebSocketIngressRouter(
				t,
				map[string]string{service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeAuto},
				[]service.Account{newIngressFixtureAccount(101, false), newIngressFixtureAccount(102, true)},
			)
			checkIngressHandshake(t, router, path, ingressTestAuth, http.StatusSwitchingProtocols)
		})

		t.Run("auto_empty_pool_preserves_upgrade"+path, func(t *testing.T) {
			router, _, _ := newOpenAIWebSocketIngressRouter(
				t,
				map[string]string{service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeAuto},
				nil,
			)
			checkIngressHandshake(t, router, path, ingressTestAuth, http.StatusSwitchingProtocols)
		})
	}
}

func TestOpenAIWebSocketIngressLeavesOtherUpgradesAlone(t *testing.T) {
	router, _, _ := newOpenAIWebSocketIngressRouter(
		t,
		map[string]string{service.SettingKeyOpenAIWebSocketIngressMode: service.OpenAIWebSocketIngressModeDisabled},
		[]service.Account{newIngressFixtureAccount(101, false)},
	)
	for _, path := range []string{"/v1/realtime", "/realtime", "/v1/tts"} {
		t.Run(strings.TrimPrefix(path, "/"), func(t *testing.T) {
			body := checkIngressHandshake(t, router, path, ingressTestAuth, http.StatusNotFound)
			require.Equal(t, "not_found_error", body.Get("error.type").String())
		})
	}
}
