//go:build unit

package handler

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestQQOAuthErrorsKeepProviderDetailsPrivate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const privateDetail = "synthetic-private-response-marker"
	stages := []struct {
		name, path, code, description string
		calls                         int
	}{
		{"token", "/oauth2.0/token", "qq_token_exchange_failed", "QQ token exchange failed", 1},
		{"openid", "/oauth2.0/me", "qq_openid_fetch_failed", "QQ identity lookup failed", 2},
		{"userinfo", "/user/get_user_info", "qq_userinfo_fetch_failed", "QQ profile lookup failed", 3},
	}
	for _, stage := range stages {
		for _, failure := range []struct {
			name, body string
			status     int
			transport  bool
		}{
			{"JSON", `{"error":1,"error_description":"` + privateDetail + `"}`, 200, false},
			{"JSONP", `callback({"error":1,"error_description":"` + privateDetail + `"});`, 200, false},
			{"form", "error=" + privateDetail + "&error_description=" + privateDetail, 200, false},
			{"HTTP JSON", `{"error":1,"error_description":"` + privateDetail + `"}`, 400, false},
			{"HTTP JSONP", `callback({"error":1,"error_description":"` + privateDetail + `"});`, 502, false},
			{"HTTP form", "error=1&error_description=" + privateDetail, 400, false},
			{"malformed", privateDetail, 200, false},
			{"transport", "", 0, true},
			{"ret JSON", `{"ret":-1,"msg":"` + privateDetail + `"}`, 200, false},
			{"ret JSONP", `callback({"ret":-1,"msg":"` + privateDetail + `"});`, 200, false},
		} {
			t.Run(stage.name+"/"+failure.name, func(t *testing.T) {
				handler, db := newOAuthPendingFlowTestHandlerWithDependencies(t, oauthPendingFlowTestHandlerOptions{})
				t.Cleanup(func() { _ = db.Close() })
				cfg := config.QQConnectConfig{
					Enabled: true, AppID: qqTestAppID, AppKey: privateDetail,
					RedirectURL: qqTestRedirect, FrontendRedirectURL: "/auth/qq/callback",
				}
				handler.settingSvc = nil
				handler.cfg = &config.Config{QQ: cfg}
				calls := 0
				handler.qqOAuthHTTPClient = &http.Client{Transport: qqTestTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					body, status := "", http.StatusOK
					if r.URL.Path == stage.path {
						if failure.transport {
							return nil, errors.New(privateDetail + " " + r.URL.String())
						}
						body, status = failure.body, failure.status
					} else {
						switch r.URL.Path {
						case "/oauth2.0/token":
							body = `{"access_token":"` + privateDetail + `"}`
						case "/oauth2.0/me":
							body = `{"client_id":"` + qqTestAppID + `","openid":"` + qqTestOpenID + `"}`
						default:
							t.Fatal("unexpected request after failed stage")
						}
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
				})}

				// The client also keeps free provider text out of internal errors.
				client := qqOAuthClient{config: cfg, httpClient: handler.qqOAuthHTTPClient}
				var err error
				switch stage.name {
				case "token":
					_, err = client.exchangeCode(t.Context(), privateDetail)
				case "openid":
					_, err = client.getOpenID(t.Context(), privateDetail)
				case "userinfo":
					_, err = client.getUserInfo(t.Context(), privateDetail, qqTestOpenID)
				}
				require.Error(t, err)
				require.NotContains(t, err.Error(), privateDetail)
				require.NotContains(t, err.Error(), "client_secret=")
				calls = 0

				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequest(http.MethodGet, qqOAuthCookiePath+"/callback?code="+privateDetail+"&state=fixture-state", nil)
				c.Request.AddCookie(&http.Cookie{Name: qqOAuthStateCookie, Value: encodeCookieValue("fixture-state")})
				c.Request.AddCookie(&http.Cookie{Name: oauthPendingBrowserCookieName, Value: encodeCookieValue("fixture-browser")})
				handler.QQOAuthCallback(c)

				requireQQSafeErrorLocation(t, recorder, stage.code, stage.description, privateDetail, failure.body)
				require.Equal(t, stage.calls, calls)
				require.Nil(t, findCookie(recorder.Result().Cookies(), oauthPendingSessionCookieName))
				count, err := db.PendingAuthSession.Query().Count(t.Context())
				require.NoError(t, err)
				require.Zero(t, count)
			})
		}
	}
}

func TestQQOAuthCallbackAuthorizationErrorIsFixed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const privateDetail = "synthetic-authorization-detail"
	handler := &AuthHandler{cfg: &config.Config{QQ: config.QQConnectConfig{
		Enabled: true, AppID: qqTestAppID, AppKey: privateDetail,
		RedirectURL: qqTestRedirect, FrontendRedirectURL: "/auth/qq/callback",
	}}, qqOAuthHTTPClient: &http.Client{Transport: qqTestTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("authorization error must not contact QQ")
		return nil, errors.New("unexpected request")
	})}}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	query := url.Values{"error": {privateDetail}, "error_description": {privateDetail}, "msg": {privateDetail}}
	c.Request = httptest.NewRequest(http.MethodGet, qqOAuthCookiePath+"/callback?"+query.Encode(), nil)
	handler.QQOAuthCallback(c)
	requireQQSafeErrorLocation(t, recorder, "qq_authorization_failed", "QQ authorization failed", privateDetail)
}

func requireQQSafeErrorLocation(t *testing.T, recorder *httptest.ResponseRecorder, code, description string, privateValues ...string) {
	t.Helper()
	require.Equal(t, http.StatusFound, recorder.Code)
	location := recorder.Header().Get("Location")
	u, err := url.Parse(location)
	require.NoError(t, err)
	require.Equal(t, "/auth/qq/callback", u.Path)
	fragment, err := url.ParseQuery(u.Fragment)
	require.NoError(t, err)
	require.Equal(t, url.Values{"error": {"provider_error"}, "error_message": {code}, "error_description": {description}}, fragment)
	for _, value := range privateValues {
		if value != "" {
			require.NotContains(t, location, value)
			require.NotContains(t, u.Fragment, value)
		}
	}
	require.NotContains(t, location, "client_secret")
	require.NotContains(t, location, "graph.qq.com")
	requireCookieCleared(t, recorder, qqOAuthStateCookie)
}
