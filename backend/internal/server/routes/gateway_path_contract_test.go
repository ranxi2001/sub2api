package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Exercise the actual registry and API-key middleware, including streaming and
// WebSocket ingress. No credentials, upstream requests or billable calls are used.
func TestGatewayPathContractRealAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	calls := 0
	r.Use(func(c *gin.Context) { calls++; c.Next() })
	cfg := &config.Config{Gateway: config.GatewayConfig{MaxBodySize: 1 << 20, TextMaxBodySize: 1 << 20}}
	RegisterGatewayRoutes(r, &handler.Handlers{Gateway: &handler.GatewayHandler{}, OpenAIGateway: &handler.OpenAIGatewayHandler{}, AsyncImage: handler.NewAsyncImageHandler(nil, nil)}, middleware.NewAPIKeyAuthMiddleware(nil, nil, cfg), nil, nil, nil, nil, nil, cfg)
	h := middleware.GatewayPathAlias(r)
	for _, tc := range []struct{ method, path, canonical string }{
		{"POST", "/messages", "/v1/messages"},
		{"POST", "/v1/v1//chat/completions/", "/v1/chat/completions"},
		{"POST", "/v1/v1/responses", "/v1/responses"},
		{"POST", "/v1/v1/images/edits", "/v1/images/edits"},
		{"POST", "/v1/v1/videos", "/v1/videos"},
		{"GET", "/v1/v1/responses/", "/v1/responses"},
		{"GET", "/v1/v1/realtime", "/v1/realtime"},
		{"GET", "/backend-api/codex/v1/responses", "/backend-api/codex/responses"},
		{"POST", "/antigravity/v1/v1/messages", "/antigravity/v1/messages"},
		{"DELETE", "/v1/v1/images/batches/example", "/v1/images/batches/example"},
		{"PATCH", "/v1/v1/custom-voices/example", "/v1/custom-voices/example"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			var canonicalBody string
			for i, path := range []string{tc.canonical, tc.path} {
				calls = 0
				req := httptest.NewRequest(tc.method, path, strings.NewReader(`{"model":"example","stream":true}`))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "text/event-stream")
				if tc.method == "GET" {
					req.Header.Set("Connection", "Upgrade")
					req.Header.Set("Upgrade", "websocket")
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				require.Equal(t, http.StatusUnauthorized, w.Code)
				require.Equal(t, 1, calls, "exactly one entry into the authentication chain")
				require.Empty(t, w.Header().Get("Location"), "POST and WS must not redirect")
				if i == 0 {
					canonicalBody = w.Body.String()
				} else {
					require.JSONEq(t, canonicalBody, w.Body.String())
				}
			}
		})
	}
}

func TestGatewayPathContractBoundaries(t *testing.T) {
	r, probe := newGatewayPathAliasRoutesRouter(t)
	h := middleware.GatewayPathAlias(r)
	for _, path := range []string{
		"/v1beta/v1beta/models", "/v1/v1beta/models", "/backend-api/codex/v1beta/responses",
		"/backend-api/codex/v1evil/responses", "/backend-api/codex/v1/v1evil/responses", "/backend-api/codex/v1x/v1/responses",
		"/v1/v1evil/responses",
		"/api/v1/v1/admin/models", "/v1/v1/unknown", "/v1/v1/responses/../compact",
		"/v1/v1/responses/%2e%2e/compact", "/v1%2fv1/responses", "/%76%31/v1/responses",
		"/v1/v1/responses/%252e%252e/compact", "/v1/v1/responses/a%5cb",
	} {
		probe.reset()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path+"?key=must-not-appear", strings.NewReader(`{}`)))
		require.Equal(t, http.StatusNotFound, w.Code, path)
		require.Empty(t, probe.seen, path)
		require.NotContains(t, w.Body.String(), "must-not-appear")
	}
	// Wrong methods may not inherit another method's alias.
	for _, method := range []string{"HEAD", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		probe.reset()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/v1/v1/messages", nil))
		require.Equal(t, http.StatusNotFound, w.Code, method)
		require.Empty(t, probe.seen)
	}
	// A version-looking suffix is forwarded unchanged to the existing subpath guard.
	probe.reset()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/responses/v1/v1/compact", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Equal(t, "/v1/responses/v1/v1/compact", probe.last(t).Path)
	// Query is opaque and URL/request objects owned by the caller remain unchanged.
	probe.reset()
	req := httptest.NewRequest("POST", "//v1/v1//responses/?trace=%2F&key=opaque", strings.NewReader(`{"stream":true}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Len(t, probe.seen, 1)
	require.Equal(t, "trace=%2F&key=opaque", probe.last(t).RawQuery)
	require.Equal(t, `{"stream":true}`, probe.last(t).Body)
	require.Equal(t, "//v1/v1//responses/", req.URL.Path)
}

func TestGatewayPathContractPreservesEncodedCanonical(t *testing.T) {
	r, probe := newGatewayPathAliasRoutesRouter(t)
	h := middleware.GatewayPathAlias(r)
	for _, path := range []string{"/v1/responses%2fcompact", "/v1/%72esponses", "/v1/models/model%2Dname"} {
		method := "POST"
		if strings.Contains(path, "models") {
			method = "GET"
		}
		req := httptest.NewRequest(method, path+"?trace=%2F", strings.NewReader(`{}`))
		originalURL := *req.URL
		probe.reset()
		before := httptest.NewRecorder()
		r.ServeHTTP(before, req)
		require.Equal(t, http.StatusUnauthorized, before.Code)
		expected := probe.last(t)
		probe.reset()
		req = httptest.NewRequest(method, path+"?trace=%2F", strings.NewReader(`{}`))
		after := httptest.NewRecorder()
		h.ServeHTTP(after, req)
		require.Equal(t, before.Code, after.Code)
		require.Equal(t, before.Body.String(), after.Body.String())
		require.Len(t, probe.seen, 1)
		require.Equal(t, expected, probe.last(t))
		require.Equal(t, originalURL, *req.URL)
	}
	// Rewritten auth uses canonical URL.Path while the request target remains original.
	probe.reset()
	req := httptest.NewRequest("POST", "/v1/v1/responses?trace=%2F", strings.NewReader(`{}`))
	h.ServeHTTP(httptest.NewRecorder(), req)
	require.Equal(t, "/v1/responses", probe.last(t).Path)
	require.Equal(t, "/v1/v1/responses?trace=%2F", probe.last(t).RequestURI)
}
