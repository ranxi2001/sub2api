//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/authidentity"
	"github.com/Wei-Shaw/sub2api/internal/config"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	qqTestAppID    = "123456789"
	qqTestAppKey   = "app secret&key"
	qqTestOpenID   = "QQ-App-Scoped-OpenID"
	qqTestRedirect = "https://api.example.com/api/v1/auth/oauth/qq/callback"
)

type qqTestTransport func(*http.Request) (*http.Response, error)

func (f qqTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQQOAuthClientResponses(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, want, wantError string
		status                            int
	}{
		{name: "token JSON", path: "/oauth2.0/token", body: `{"access_token":"token"}`, want: "token"},
		{name: "token JSONP", path: "/oauth2.0/token", body: ` callback ( {"access_token":"token"} ); `, want: "token"},
		{name: "token form", path: "/oauth2.0/token", body: `access_token=a%2Bb%26c&expires_in=600`, want: "a+b&c"},
		{name: "token duplicate", path: "/oauth2.0/token", body: `access_token=a&access_token=b`, wantError: "unrecognized"},
		{name: "token JSONP trailing script", path: "/oauth2.0/token", body: `callback({"access_token":"token"}); other()`, wantError: "invalid"},
		{name: "token error JSONP", path: "/oauth2.0/token", body: `callback({"error":100019,"error_description":"code expired"});`, wantError: "provider rejected request"},
		{name: "token error form", path: "/oauth2.0/token", status: 400, body: `error=100019&error_description=code+expired`, wantError: "HTTP 400"},
		{name: "openid JSON", path: "/oauth2.0/me", body: `{"client_id":"123456789","openid":"open"}`, want: "open"},
		{name: "openid JSONP without client ID", path: "/oauth2.0/me", body: `callback( {"openid":"open"} );`, want: "open"},
		{name: "openid app mismatch", path: "/oauth2.0/me", body: `{"client_id":"other","openid":"open"}`, wantError: "client_id does not match"},
		{name: "openid missing", path: "/oauth2.0/me", body: `{"openid":" "}`, wantError: "missing openid"},
		{name: "openid error", path: "/oauth2.0/me", body: `callback({"error":100016,"error_description":"invalid token"});`, wantError: "provider rejected request"},
		{name: "userinfo JSON", path: "/user/get_user_info", body: `{"ret":0,"nickname":"Nick","figureurl_qq_2":"large","figureurl_qq_1":"small"}`, want: "Nick,large,small"},
		{name: "userinfo JSONP", path: "/user/get_user_info", body: `callback({"ret":0,"nickname":"Nick","figureurl_qq_1":"small"});`, want: "Nick,,small"},
		{name: "userinfo error", path: "/user/get_user_info", body: `{"ret":-1,"msg":"denied"}`, wantError: "user info request rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := tc.status
			if status == 0 {
				status = http.StatusOK
			}
			client := qqOAuthClient{config: config.QQConnectConfig{AppID: qqTestAppID}, httpClient: &http.Client{Transport: qqTestTransport(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, tc.path, r.URL.Path)
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			var got string
			var err error
			switch tc.path {
			case "/oauth2.0/token":
				got, err = client.exchangeCode(t.Context(), "code")
			case "/oauth2.0/me":
				got, err = client.getOpenID(t.Context(), "token")
			case "/user/get_user_info":
				info, infoErr := client.getUserInfo(t.Context(), "token", "open")
				got, err = strings.Join([]string{info.Nickname, info.AvatarLarge, info.AvatarSmall}, ","), infoErr
			}
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestQQOAuthStartAndCallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, scenario := range []string{"bound login", "unbound signup", "registration closed", "bind current user", "duplicate bind", "invalid state"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			settings := map[string]string{
				service.SettingKeyQQConnectEnabled:     "true",
				service.SettingKeyQQConnectAppID:       qqTestAppID,
				service.SettingKeyQQConnectAppKey:      qqTestAppKey,
				service.SettingKeyQQConnectRedirectURL: qqTestRedirect,
				service.SettingKeyRegistrationEnabled:  boolSettingValue(scenario != "registration closed"),
			}
			const signupEmail = "qq-new@example.com"
			const signupCode = "123456"
			handler, db := newOAuthPendingFlowTestHandlerWithDependencies(t, oauthPendingFlowTestHandlerOptions{
				settingValues:      settings,
				emailVerifyEnabled: true,
				emailCache: &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{
					signupEmail: {Code: signupCode, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)},
				}},
			})
			t.Cleanup(func() { _ = db.Close() })
			handler.cfg = &config.Config{JWT: config.JWTConfig{Secret: "test-secret"}}
			upstreamCalls := 0
			handler.qqOAuthHTTPClient = &http.Client{Transport: qqTestTransport(func(r *http.Request) (*http.Response, error) {
				upstreamCalls++
				require.Equal(t, "https", r.URL.Scheme)
				require.Equal(t, "graph.qq.com", r.URL.Host)
				require.Equal(t, http.MethodGet, r.Method)
				q := r.URL.Query()
				var body string
				switch r.URL.Path {
				case "/oauth2.0/token":
					require.Equal(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {qqTestAppID}, "client_secret": {qqTestAppKey}, "code": {"qq-code"}, "redirect_uri": {qqTestRedirect}, "fmt": {"json"}}, q)
					body = `access_token=qq-access-token&expires_in=600`
				case "/oauth2.0/me":
					require.Equal(t, url.Values{"access_token": {"qq-access-token"}, "fmt": {"json"}}, q)
					body = `callback({"client_id":"` + qqTestAppID + `","openid":"` + qqTestOpenID + `"});`
				case "/user/get_user_info":
					require.Equal(t, url.Values{"access_token": {"qq-access-token"}, "oauth_consumer_key": {qqTestAppID}, "openid": {qqTestOpenID}}, q)
					body = `{"ret":0,"nickname":"QQ User","figureurl_qq_1":"https://avatar.example/qq.jpg"}`
				default:
					t.Fatalf("unexpected upstream path %q", r.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			newUser := func(email string) *dbent.User {
				user, err := db.User.Create().SetEmail(email).SetPasswordHash("hash").SetStatus(service.StatusActive).Save(ctx)
				require.NoError(t, err)
				return user
			}
			if scenario == "registration closed" {
				user := newUser("existing@example.com")
				passwordHash, err := handler.authService.HashPassword("qq-password")
				require.NoError(t, err)
				require.NoError(t, db.User.UpdateOneID(user.ID).SetPasswordHash(passwordHash).Exec(ctx))
			}
			var boundUser, bindingUser *dbent.User
			if scenario == "bound login" || scenario == "duplicate bind" {
				boundUser = newUser("qq-bound@example.com")
				_, err := db.AuthIdentity.Create().SetUserID(boundUser.ID).SetProviderType("qq").SetProviderKey(qqTestAppID).SetProviderSubject(qqTestOpenID).Save(ctx)
				require.NoError(t, err)
			}
			startRecord := httptest.NewRecorder()
			start, _ := gin.CreateTestContext(startRecord)
			start.Request = httptest.NewRequest(http.MethodGet, qqOAuthCookiePath+"/start?redirect=/usage", nil)
			if scenario == "bind current user" || scenario == "duplicate bind" {
				bindingUser = newUser("qq-binding@example.com")
				start.Request = httptest.NewRequest(http.MethodGet, qqOAuthCookiePath+"/bind/start?intent=bind_current_user", nil)
				start.Set(string(servermiddleware.ContextKeyUser), servermiddleware.AuthSubject{UserID: bindingUser.ID})
			}
			if scenario == "unbound signup" {
				start.Request.Method = http.MethodPost
			}
			handler.QQOAuthStart(start)
			location := startRecord.Header().Get("Location")
			if start.Request.Method == http.MethodPost {
				require.Equal(t, http.StatusOK, startRecord.Code, startRecord.Body.String())
				location, _ = decodeJSONResponseData(t, startRecord)["authorize_url"].(string)
			} else {
				require.Equal(t, http.StatusFound, startRecord.Code, startRecord.Body.String())
			}
			authorize, err := url.Parse(location)
			require.NoError(t, err)
			require.Equal(t, "https://graph.qq.com/oauth2.0/authorize", authorize.Scheme+"://"+authorize.Host+authorize.Path)
			state := authorize.Query().Get("state")
			require.NotEmpty(t, state)
			require.Equal(t, url.Values{"response_type": {"code"}, "client_id": {qqTestAppID}, "redirect_uri": {qqTestRedirect}, "state": {state}, "scope": {"get_user_info"}}, authorize.Query())
			if scenario == "invalid state" {
				state = "different-state"
			}
			callbackRecord := httptest.NewRecorder()
			callback, _ := gin.CreateTestContext(callbackRecord)
			callback.Request = httptest.NewRequest(http.MethodGet, qqOAuthCookiePath+"/callback?code=qq-code&state="+url.QueryEscape(state), nil)
			startCookies := startRecord.Result().Cookies()
			for _, cookie := range startCookies {
				if cookie.MaxAge >= 0 {
					callback.Request.AddCookie(cookie)
				}
			}
			handler.QQOAuthCallback(callback)
			require.Equal(t, http.StatusFound, callbackRecord.Code, callbackRecord.Body.String())
			requireCookieCleared(t, callbackRecord, qqOAuthStateCookie)
			if scenario == "invalid state" || scenario == "duplicate bind" {
				if scenario == "invalid state" {
					require.Contains(t, callbackRecord.Header().Get("Location"), "error=invalid_state")
					require.Zero(t, upstreamCalls)
				} else {
					require.Contains(t, callbackRecord.Header().Get("Location"), "error=ownership_conflict")
					require.Equal(t, 2, upstreamCalls)
				}
				require.Nil(t, findCookie(callbackRecord.Result().Cookies(), oauthPendingSessionCookieName))
				return
			}
			require.Equal(t, 3, upstreamCalls)
			require.Equal(t, "/auth/qq/callback", callbackRecord.Header().Get("Location"))
			sessionCookie := findCookie(callbackRecord.Result().Cookies(), oauthPendingSessionCookieName)
			require.NotNil(t, sessionCookie)
			browserCookie := findCookie(startCookies, oauthPendingBrowserCookieName)
			require.NotNil(t, browserCookie)
			session, err := db.PendingAuthSession.Query().Only(ctx)
			require.NoError(t, err)
			require.Equal(t, "qq", session.ProviderType)
			require.Equal(t, qqTestAppID, session.ProviderKey)
			require.Equal(t, qqTestOpenID, session.ProviderSubject)
			require.Equal(t, "https://avatar.example/qq.jpg", session.UpstreamIdentityClaims["suggested_avatar_url"])
			require.NotContains(t, session.UpstreamIdentityClaims, "access_token")
			pendingRequest := func(path, body string, handlerFunc gin.HandlerFunc) *httptest.ResponseRecorder {
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/oauth/pending/"+path, strings.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				c.Request.AddCookie(browserCookie)
				c.Request.AddCookie(sessionCookie)
				handlerFunc(c)
				return recorder
			}
			exchange := pendingRequest("exchange", "{}", handler.ExchangePendingOAuthCompletion)
			require.Equal(t, http.StatusOK, exchange.Code, exchange.Body.String())
			payload := decodeJSONResponseData(t, exchange)
			switch scenario {
			case "bound login":
				require.Equal(t, boundUser.ID, *session.TargetUserID)
				require.Equal(t, "/usage", payload["redirect"])
				accessToken, ok := payload["access_token"].(string)
				require.True(t, ok, "expected a login token")
				claims, err := handler.authService.ValidateToken(accessToken)
				require.NoError(t, err)
				require.Equal(t, boundUser.ID, claims.UserID)
			case "bind current user":
				require.Equal(t, oauthIntentBindCurrentUser, session.Intent)
				require.Equal(t, bindingUser.ID, *session.TargetUserID)
				require.Equal(t, "/profile", payload["redirect"])
				require.NotContains(t, payload, "access_token")
				require.Equal(t, true, payload["adoption_required"])
				finalized := pendingRequest("exchange", `{"adopt_display_name":false,"adopt_avatar":false}`, handler.ExchangePendingOAuthCompletion)
				require.Equal(t, http.StatusOK, finalized.Code, finalized.Body.String())
				finalPayload := decodeJSONResponseData(t, finalized)
				require.Equal(t, "/profile", finalPayload["redirect"])
				require.NotContains(t, finalPayload, "access_token")
				requireQQIdentityOwner(t, ctx, db, bindingUser.ID)
			case "unbound signup", "registration closed":
				require.Nil(t, session.TargetUserID)
				require.True(t, strings.HasSuffix(session.ResolvedEmail, service.QQConnectSyntheticEmailDomain))
				require.NotContains(t, payload, "access_token")
				require.Equal(t, scenario != "registration closed", payload["create_account_allowed"])
				registration := map[string]string{"email": signupEmail, "password": "qq-password"}
				body, err := json.Marshal(registration)
				require.NoError(t, err)
				denied := pendingRequest("create-account", string(body), handler.CreatePendingOAuthAccount)
				require.GreaterOrEqual(t, denied.Code, http.StatusBadRequest, denied.Body.String())
				if scenario == "registration closed" {
					require.Equal(t, "bind_login_required", payload["step"])
					bound := pendingRequest("bind-login", `{"email":"existing@example.com","password":"qq-password"}`, handler.BindPendingOAuthLogin)
					require.Equal(t, http.StatusOK, bound.Code, bound.Body.String())
					var tokens struct {
						AccessToken string `json:"access_token"`
					}
					require.NoError(t, json.Unmarshal(bound.Body.Bytes(), &tokens))
					require.NotEmpty(t, tokens.AccessToken)
					claims, err := handler.authService.ValidateToken(tokens.AccessToken)
					require.NoError(t, err)
					requireQQIdentityOwner(t, ctx, db, claims.UserID)
					return
				}
				require.Equal(t, oauthPendingChoiceStep, payload["step"])
				registration["verify_code"] = signupCode
				body, err = json.Marshal(registration)
				require.NoError(t, err)
				created := pendingRequest("create-account", string(body), handler.CreatePendingOAuthAccount)
				require.Equal(t, http.StatusOK, created.Code, created.Body.String())
				user, err := db.User.Query().Only(ctx)
				require.NoError(t, err)
				require.Equal(t, "qq", user.SignupSource)
				requireQQIdentityOwner(t, ctx, db, user.ID)
			}
		})
	}
}

func requireQQIdentityOwner(t *testing.T, ctx context.Context, db *dbent.Client, userID int64) {
	t.Helper()
	identity, err := db.AuthIdentity.Query().Where(authidentity.ProviderTypeEQ("qq")).Only(ctx)
	require.NoError(t, err)
	require.Equal(t, userID, identity.UserID)
	require.Equal(t, qqTestAppID, identity.ProviderKey)
	require.Equal(t, qqTestOpenID, identity.ProviderSubject)
}
