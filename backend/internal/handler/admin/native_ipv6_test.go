//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ipv6AdminStub struct {
	*stubAdminService
	svc service.NativeIPv6Admin
}

func (s *ipv6AdminStub) NativeIPv6() service.NativeIPv6Admin { return s.svc }

type ipv6HandlerService struct {
	*service.NativeIPv6Service
	calls int
}

func (r *ipv6HandlerService) Allocate(context.Context) (*service.Proxy, error) {
	r.calls++
	return &service.Proxy{ID: 5, Host: "2001:db8::5", Protocol: "ipv6", Status: service.StatusActive}, nil
}

func TestNativeIPv6Handlers(t *testing.T) {
	old := service.DefaultIdempotencyCoordinator()
	service.SetDefaultIdempotencyCoordinator(service.NewIdempotencyCoordinator(newMemoryIdempotencyRepoStub(), service.DefaultIdempotencyConfig()))
	t.Cleanup(func() { service.SetDefaultIdempotencyCoordinator(old) })
	settings := &performanceSettingsRepo{values: map[string]string{}}
	svc := &ipv6HandlerService{NativeIPv6Service: service.NewNativeIPv6Service(config.NativeIPv6Config{Prefix: "2001:db8::/64", Interface: "eth0"}, nil, settings)}
	h := NewProxyHandler(&ipv6AdminStub{newStubAdminService(), svc})
	router := gin.New()
	const path = "/api/v1/admin/proxies/native-ipv6"
	router.GET(path, h.NativeIPv6Status)
	router.PUT(path, h.UpdateNativeIPv6)
	router.POST(path+"/allocate", h.AllocateNativeIPv6)
	call := func(method, route, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, route, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "allocate-test")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		return w
	}
	require.Contains(t, call("GET", path, "", 200).Body.String(), `"auto_assign":false`)
	call("PUT", path, "{}", 400)
	require.Contains(t, call("PUT", path, `{"auto_assign":true}`, 200).Body.String(), `"auto_assign":true`)
	require.Contains(t, call("PUT", path, `{"auto_assign":false}`, 200).Body.String(), `"auto_assign":false`)
	first := call("POST", path+"/allocate", "{}", 200)
	second := call("POST", path+"/allocate", "{}", 200)
	require.Equal(t, "true", second.Header().Get("X-Idempotency-Replayed"))
	require.JSONEq(t, first.Body.String(), second.Body.String())
	require.Contains(t, first.Body.String(), `"protocol":"ipv6"`)
	require.Contains(t, first.Body.String(), `"port":0`)
	require.Equal(t, 1, svc.calls)
}

type ipv6GuardAdmin struct {
	*initialProxyPreparerStub
	svc *service.NativeIPv6Service
}

func (a *ipv6GuardAdmin) NativeIPv6() service.NativeIPv6Admin { return a.svc }

func TestNativeIPv6OAuthGuardPriority(t *testing.T) {
	id := int64(8)
	admin := &ipv6GuardAdmin{initialProxyPreparerStub: &initialProxyPreparerStub{id: &id},
		svc: service.NewNativeIPv6Service(config.NativeIPv6Config{Prefix: "2001:db8::/64", Interface: "eth0"}, nil, nil)}
	h := &AccountHandler{adminService: admin}
	const route = "/api/v1/admin/openai/refresh-token"
	for _, tc := range []struct {
		body string
		want int64
	}{{`{"proxy_id":0}`, 0}, {`{"proxy_id":5}`, 5}, {"{}", id}} {
		router := gin.New()
		router.Use(h.InitialOAuthProxyGuard)
		router.POST(route, func(c *gin.Context) {
			var req CreateAccountRequest
			require.NoError(t, json.NewDecoder(c.Request.Body).Decode(&req))
			require.NotNil(t, req.ProxyID)
			require.Equal(t, tc.want, *req.ProxyID)
			c.Status(http.StatusNoContent)
		})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, route, strings.NewReader(tc.body)))
		require.Equal(t, http.StatusNoContent, w.Code)
	}
	require.Equal(t, 1, admin.calls)
}

func TestNativeIPv6CreateAccountSelection(t *testing.T) {
	svc := newStubAdminService()
	h := &AccountHandler{adminService: svc}
	router := gin.New()
	router.POST("/accounts", h.Create)
	for _, extra := range []string{",\"proxy_id\":0", ""} {
		body := `{"name":"test","platform":"anthropic","type":"apikey","credentials":{}` + extra + "}"
		req := httptest.NewRequest(http.MethodPost, "/accounts", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}
	require.Len(t, svc.createdAccounts, 2)
	require.NotNil(t, svc.createdAccounts[0].ProxyID)
	require.Zero(t, *svc.createdAccounts[0].ProxyID)
	require.Nil(t, svc.createdAccounts[1].ProxyID)
}

func TestNativeIPv6DataNotPortable(t *testing.T) {
	p := service.Proxy{ID: 4, Protocol: "ipv6", Host: "2001:db8::4", Status: service.StatusActive}
	require.ErrorContains(t, validateDataProxy(DataProxy{Protocol: p.Protocol, Host: p.Host}), "cannot be imported")
	proxies, ps := setupProxyDataRouter()
	accounts, as := setupAccountDataRouter()
	ps.proxies, as.proxies = []service.Proxy{p}, []service.Proxy{p}
	as.accounts = []service.Account{{ID: 1, Name: "native", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, ProxyID: &p.ID}}
	for name, router := range map[string]*gin.Engine{"proxies": proxies, "accounts": accounts} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/admin/"+name+"/data", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.NotContains(t, w.Body.String(), p.Host)
		var response dataResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		require.Empty(t, response.Data.Proxies)
		if name == "accounts" {
			require.Len(t, response.Data.Accounts, 1)
			require.Nil(t, response.Data.Accounts[0].ProxyKey)
		}
	}
}
