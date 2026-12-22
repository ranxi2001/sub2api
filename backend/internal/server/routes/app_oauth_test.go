package routes

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestAppOAuthRejectOwnershipInput(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/", strings.NewReader(`{"client_id":"example","user_id":42}`))
	require.False(t, appJSON(c, &service.AppRequest{}))
	require.Empty(t, dto.APIKeyFromService(&service.APIKey{Key: "app:locator"}).Key)
	require.Equal(t, "personal", dto.APIKeyFromService(&service.APIKey{Key: "personal"}).Key)
}

func appString(t *testing.T, data map[string]any, field string) string {
	t.Helper()
	value, ok := data[field].(string)
	require.True(t, ok, "expected string field %s", field)
	require.NotEmpty(t, value, "empty field %s", field)
	return value
}

// Use only a disposable local database, never the service configuration.
func TestAppOAuthPostgres(t *testing.T) {
	dsn := os.Getenv("APP_OAUTH_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set APP_OAUTH_TEST_POSTGRES to an empty disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	schema := fmt.Sprintf("app_test_%d", time.Now().UnixNano())
	_, err = db.Exec("CREATE DATABASE " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, dropErr := db.Exec("DROP DATABASE " + schema)
		require.NoError(t, dropErr)
	})
	conn, err := sql.Open("postgres", dsn+" dbname="+schema)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	err = repository.ApplyMigrations(ctx, conn)
	// Some PostgreSQL versions check the long report literal even on empty input.
	if err != nil && strings.Contains(err.Error(), "109_auth_identity_compat_backfill.sql: pq: value too long") {
		_, err = conn.Exec(`ALTER TABLE auth_identity_migration_reports ALTER COLUMN report_type TYPE text`)
		require.NoError(t, err)
		err = repository.ApplyMigrations(ctx, conn)
	}
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, conn)))
	conn.SetMaxOpenConns(1)
	cfg := &config.Config{}
	keys := service.NewAPIKeyService(repository.NewAPIKeyRepository(client, conn), repository.NewUserRepository(client, conn), repository.NewGroupRepository(client, conn), repository.NewUserSubscriptionRepository(client), nil, nil, cfg)
	s := service.NewAppOAuthService(conn, keys)
	keys.AppOAuth = s
	var uid, group int64
	require.NoError(t, conn.QueryRow(`INSERT INTO users(email,password_hash) VALUES('fixture@example.invalid','unused') RETURNING id`).Scan(&uid))
	require.NoError(t, conn.QueryRow(`INSERT INTO groups(name,platform) VALUES('app-fixture','openai') RETURNING id`).Scan(&group))
	scopes := "profile models:read inference:invoke usage:read balance:read offline_access"
	a := service.OAuthApp{ClientID: "first", Name: "Test", Launch: "https://app.example/start", Redirects: []string{"https://app.example/callback"}, Allowed: strings.Fields(scopes), Status: "active", Consent: "auto", GroupID: group, Model: "test", Models: []string{"test"}, AutoKey: true}
	secret, err := s.Save(ctx, "", "create", a)
	require.NoError(t, err)
	a.ClientID = "second"
	second, err := s.Save(ctx, "", "create", a)
	require.NoError(t, err)
	verifier := strings.Repeat("a", 43)
	digest := sha256.Sum256([]byte(verifier))
	r := service.AppRequest{ClientID: "first", Response: "code", Redirect: a.Redirects[0], State: "opaque", Scope: scopes, Challenge: base64.RawURLEncoding.EncodeToString(digest[:]), Method: "S256"}
	issue := func(approve, confirm bool) url.Values {
		t.Helper()
		preview, e := s.Preview(ctx, uid, r)
		require.NoError(t, e)
		require.Equal(t, confirm, preview["needs_confirmation"])
		req := appString(t, preview, "request_id")
		_, e = s.Decision(ctx, uid+1, req, true)
		require.Error(t, e)
		cb, e := s.Decision(ctx, uid, req, approve)
		require.NoError(t, e)
		u, e := url.Parse(cb)
		require.NoError(t, e)
		require.Equal(t, r.State, u.Query().Get("state"))
		if !approve {
			require.Equal(t, "access_denied", u.Query().Get("error"))
		}
		return url.Values{"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")}, "redirect_uri": {r.Redirect}, "code_verifier": {verifier}}
	}
	count := func(n int) {
		t.Helper()
		var actual int
		require.NoError(t, conn.QueryRow(`SELECT count(*) FROM api_keys WHERE key LIKE 'app:%'`).Scan(&actual))
		require.Equal(t, n, actual)
	}
	bad := r
	bad.Redirect += "/"
	_, err = s.Preview(ctx, uid, bad)
	require.Error(t, err)
	issue(false, false)
	count(0)
	expired := issue(true, false)
	_, err = conn.Exec(`UPDATE oauth_app_codes SET expires_at=now()-interval '1 second'`)
	require.NoError(t, err)
	_, err = s.Token(ctx, "first", secret, expired, false)
	require.Error(t, err)
	count(0)
	form := issue(true, false)
	_, err = s.Token(ctx, "second", second, form, false)
	require.Error(t, err)
	form.Set("code_verifier", strings.Repeat("b", 43))
	_, err = s.Token(ctx, "first", secret, form, false)
	require.Error(t, err)
	count(0)
	form.Set("code_verifier", verifier)
	form.Set("scope", "profile")
	_, err = s.Token(ctx, "first", secret, form, false)
	require.EqualError(t, err, "invalid_scope")
	form.Del("scope")
	count(0)
	forms := []url.Values{form, issue(true, false), issue(true, false)}
	conn.SetMaxOpenConns(6)
	results := make([]map[string]any, len(forms))
	errs := make([]error, len(forms))
	var wg sync.WaitGroup
	for i := range forms {
		wg.Go(func() { results[i], errs[i] = s.Token(ctx, "first", secret, forms[i], false) })
	}
	wg.Wait()
	for _, e := range errs {
		require.NoError(t, e)
	}
	count(1)
	singleWinner := func(f url.Values) map[string]any {
		t.Helper()
		var results [3]map[string]any
		var errs [3]error
		for i := range results {
			wg.Go(func() { results[i], errs[i] = s.Token(ctx, "first", secret, f, false) })
		}
		wg.Wait()
		var winner map[string]any
		for i, e := range errs {
			if e == nil {
				require.Nil(t, winner)
				winner = results[i]
			} else {
				require.EqualError(t, e, "invalid_grant")
			}
		}
		require.NotNil(t, winner)
		return winner
	}
	winner := singleWinner(issue(true, false))
	winner = singleWinner(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {appString(t, winner, "refresh_token")}})
	// Token exchange and refresh must also progress with one pool connection.
	conn.SetMaxOpenConns(1)
	_, err = s.Token(ctx, "first", secret, issue(true, false), false)
	require.NoError(t, err)
	_, err = s.Token(ctx, "first", secret, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {appString(t, winner, "refresh_token")}}, false)
	require.NoError(t, err)
	conn.SetMaxOpenConns(6)
	count(1)
	_, err = s.Token(ctx, "first", secret, form, false)
	require.Error(t, err)
	access := appString(t, results[0], "access_token")
	t.Run("browser gateway grants rotate with their session", func(t *testing.T) {
		const origin = "https://app.example"
		t.Setenv("SUB2API_BROWSER_ORIGIN", origin)
		t.Setenv("SUB2API_BROWSER_CLIENT_ID", "first")
		code := issue(true, false)
		code.Set("browser_origin", origin)
		pair, e := s.Token(ctx, "first", secret, code, false)
		require.NoError(t, e)
		browser := appString(t, pair, "browser_token")
		_, e = s.AuthenticateGateway(ctx, browser, origin)
		require.NoError(t, e)
		_, e = s.Authenticate(ctx, browser)
		require.Error(t, e)
		_, e = s.AuthenticateGateway(ctx, browser, "https://other.example")
		require.Error(t, e)
		refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {appString(t, pair, "refresh_token")}, "browser_origin": {origin}}
		next, e := s.Token(ctx, "first", secret, refresh, false)
		require.NoError(t, e)
		_, e = s.AuthenticateGateway(ctx, browser, origin)
		require.Error(t, e)
		_, e = s.AuthenticateGateway(ctx, appString(t, next, "browser_token"), origin)
		require.NoError(t, e)
		_, e = s.Token(ctx, "first", secret, url.Values{"token": {appString(t, next, "access_token")}}, true)
		require.NoError(t, e)
		_, e = s.AuthenticateGateway(ctx, appString(t, next, "browser_token"), origin)
		require.Error(t, e)
	})
	t.Run("icon changes preserve consent and pending exchanges", func(t *testing.T) {
		before, e := s.Authenticate(ctx, access)
		require.NoError(t, e)
		code := issue(true, false)
		edit := a
		edit.ClientID = "first"
		edit.Icon = "builtin:chat:#2563eb"
		edit.Parents = []string{}
		_, e = s.Save(ctx, "first", "update", edit)
		require.NoError(t, e)
		edit.Icon = "https://cdn.example/icon.png"
		edit.Quota = 100
		_, e = s.Save(ctx, "first", "icon", edit)
		require.NoError(t, e)
		after, e := s.Authenticate(ctx, access)
		require.NoError(t, e)
		require.Equal(t, before.Key.ID, after.Key.ID)
		grants, _, e := s.Grants(ctx, uid, "", 1, 20)
		require.NoError(t, e)
		require.Len(t, grants, 1)
		require.Equal(t, edit.Icon, grants[0]["icon"])
		preview, e := s.Preview(ctx, uid, r)
		require.NoError(t, e)
		require.Equal(t, edit.Icon, preview["icon"])
		require.Equal(t, a.Quota, preview["quota"])
		require.Equal(t, false, preview["needs_confirmation"])
		exchanged, e := s.Token(ctx, "first", secret, code, false)
		require.NoError(t, e)
		_, e = s.Token(ctx, "first", secret, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {appString(t, exchanged, "refresh_token")}}, false)
		require.NoError(t, e)
		count(1)
	})
	run := func(method, path, model string) int {
		router := gin.New()
		router.Handle(method, path, gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)), func(c *gin.Context) { c.Status(204) })
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(`{"model":"`+model+`"}`))
		req.Header.Set("Authorization", "Bearer "+access)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		return w.Code
	}
	p, err := s.Authenticate(ctx, access)
	require.NoError(t, err)
	profile, err := s.Resource(ctx, p, "https://site.example", false, nil, nil)
	require.NoError(t, err)
	require.NotContains(t, profile, "email")
	require.Equal(t, fmt.Sprintf("u_%d", uid), profile["sub"])
	_, err = keys.Update(ctx, p.Key.ID, uid, service.UpdateAPIKeyRequest{})
	require.Error(t, err)
	require.Error(t, keys.Delete(ctx, p.Key.ID, uid))
	_, err = keys.GetByKey(ctx, p.Key.Key)
	require.Error(t, err)
	require.True(t, p.Allows("test"))
	require.False(t, p.Allows("other"))
	require.Equal(t, 204, run("GET", "/v1/models", ""))
	require.Equal(t, 403, run("POST", "/v1/messages", "other"))
	require.Equal(t, 403, run("POST", "/v1/chat/completions", "test"))
	require.Equal(t, 403, run("POST", "/v1/responses", "test"))
	_, err = conn.Exec(`UPDATE users SET balance=12.34 WHERE id=$1`, uid)
	require.NoError(t, err)
	require.Equal(t, 204, run("POST", "/v1/responses", "test"))
	require.Equal(t, 204, run("POST", "/v1/messages", "test"))
	personal := "aat_personal_key_fixture"
	require.NoError(t, keys.ValidateCustomKey(personal))
	require.Error(t, keys.ValidateCustomKey(access))
	_, err = conn.Exec(`INSERT INTO api_keys(user_id,key,name,group_id) VALUES($1,$2,'Personal',$3)`, uid, personal, group)
	require.NoError(t, err)
	t.Run("HTTP", func(t *testing.T) {
		cache := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
		t.Cleanup(func() { require.NoError(t, cache.Close()) })
		router := gin.New()
		cfg.Server.FrontendURL = "https://site.example"
		settings := service.NewSettingService(&mcpRouteSettingsRepo{values: map[string]string{
			fmt.Sprintf("admin_compliance_acknowledgement:%d", uid): fmt.Sprintf(`{"version":%q}`, service.AdminComplianceVersion),
		}}, cfg)
		browser := func(c *gin.Context) {
			if c.GetHeader("Authorization") != "Bearer browser" {
				c.AbortWithStatus(401)
				return
			}
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: uid})
			c.Next()
		}
		RegisterAppOAuth(router.Group("/api/v1"), s, mcpRouteHandlers(), browser, browser, mcpRouteNext, mcpRouteNext, settings, nil, cache)
		call := func(method, path, auth, body string, status int) *httptest.ResponseRecorder {
			t.Helper()
			w := httptest.NewRecorder()
			req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
			if path == "app-oauth/token" {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.SetBasicAuth("first", auth)
			} else {
				req.Header.Set("Authorization", "Bearer "+auth)
				req.Header.Set("Content-Type", "application/json")
			}
			router.ServeHTTP(w, req)
			require.Equal(t, status, w.Code, path)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			return w
		}
		call("POST", "app-oauth/preview", access, "{}", 401)
		call("GET", "app-oauth/me", "browser", "", 401)
		call("GET", "app-oauth/me?user_id=7", access, "", 400)
		call("GET", "app-oauth/apps/first", "browser", "", 200)
		missing := call("GET", "app-oauth/apps/missing", "browser", "", 404)
		require.Contains(t, missing.Body.String(), `"reason":"app_not_found"`)
		for _, path := range []string{"user/app-grants", "admin/oauth-apps", "admin/oauth-apps/first/grants"} {
			var legacy struct{ Data []json.RawMessage }
			require.NoError(t, json.Unmarshal(call("GET", path, "browser", "", 200).Body.Bytes(), &legacy))
			require.NotEmpty(t, legacy.Data)
			var paged struct {
				Data struct {
					Items []json.RawMessage
					Total int
				}
			}
			require.NoError(t, json.Unmarshal(call("GET", path+"?page=1&page_size=1", "browser", "", 200).Body.Bytes(), &paged))
			require.Equal(t, len(legacy.Data), paged.Data.Total)
			require.Len(t, paged.Data.Items, 1)
			require.JSONEq(t, string(legacy.Data[0]), string(paged.Data.Items[0]))
		}
		call("PUT", "admin/oauth-apps/first/icon", access, `{"icon":""}`, 401)
		for _, body := range []string{`{}`, `{"icon":null}`, `{"icon":"","quota":3}`, `{"icon":"http://example.com"}`} {
			call("PUT", "admin/oauth-apps/first/icon", "browser", body, 400)
		}
		call("PUT", "admin/oauth-apps/first/icon", "browser", `{"icon":""}`, 200)
		call("POST", "app-oauth/token", secret, "code=a&code=b", 400)
		httpCode := issue(true, false)
		call("POST", "app-oauth/token", "wrong", httpCode.Encode(), 401)
		w := call("POST", "app-oauth/token", secret, httpCode.Encode(), 200)
		var tokens struct {
			Access string `json:"access_token"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &tokens))
		require.NotEmpty(t, tokens.Access)
		call("GET", "app-oauth/channel", tokens.Access, "", 403)
		me := call("GET", "app-oauth/me", tokens.Access, "", 200)
		require.Contains(t, me.Body.String(), `"client_id":"first"`)
		require.NotContains(t, me.Body.String(), "app:")
		require.NotContains(t, me.Body.String(), secret)
		t.Run("ordinary channel key", func(t *testing.T) {
			original, previous := r, access
			defer func() { r, access = original, previous }()
			channel := a
			channel.ClientID, channel.Models, channel.Model = "channel", nil, ""
			r.ClientID, r.Scope = channel.ClientID, "profile channel:read balance:read usage:read offline_access"
			channel.Allowed = strings.Fields(r.Scope)
			secret, err := s.Save(ctx, "", "create", channel)
			require.NoError(t, err)
			var key string
			for _, confirm := range []bool{true, false} {
				tokens, err := s.Token(ctx, channel.ClientID, secret, issue(true, confirm), false)
				require.NoError(t, err)
				principal, err := s.Authenticate(ctx, appString(t, tokens, "access_token"))
				require.NoError(t, err)
				require.True(t, principal.Has("channel:read"))
				if confirm {
					key = principal.Key.Key
					access = appString(t, tokens, "access_token")
					require.Equal(t, 403, run("GET", "/v1/models", ""))
					require.Equal(t, 403, run("POST", "/v1/responses", "test"))
					w := call("GET", "app-oauth/channel", appString(t, tokens, "access_token"), "", 200)
					require.True(t, strings.Contains(w.Body.String(), key))
					channel.Name, channel.Model = "New name", "unavailable"
					_, err = s.Save(ctx, channel.ClientID, "update", channel)
					require.NoError(t, err)

				}
				require.True(t, key == principal.Key.Key)
				require.Empty(t, dto.APIKeyFromService(principal.Key).Key)
			}
			access = key
			for _, path := range []string{"/v1/chat/completions", "/v1/images/generations", "/v1/videos", "/custom/generate"} {
				require.Equal(t, 204, run("POST", path, "another"))
			}
			grants, _, err := s.Grants(ctx, 0, channel.ClientID, 1, 20)
			require.NoError(t, err)
			require.Len(t, grants, 1)
			grantID, ok := grants[0]["id"].(int64)
			require.True(t, ok)
			require.NoError(t, s.Revoke(ctx, uid, "", grantID))
			_, err = keys.GetByKey(ctx, key)
			require.Error(t, err)
			_, err = keys.GetByKey(ctx, personal)
			require.NoError(t, err)
			_, err = s.Save(ctx, channel.ClientID, "delete", channel)
			require.NoError(t, err)
		})
	})
	var account int64
	require.NoError(t, conn.QueryRow(`INSERT INTO accounts(name,platform,type) VALUES('fixture','openai','apikey') RETURNING id`).Scan(&account))
	start := time.Now().UTC().Truncate(time.Second)
	end := start.Add(time.Minute)
	billing, ok := repository.NewUsageBillingRepository(client, conn).(service.UsageSettlementRepository)
	require.True(t, ok, "billing repository must support usage settlement")
	command := &service.UsageBillingCommand{UserID: uid, APIKeyID: p.Key.ID, AccountID: account, RequestID: "stream-test", BalanceCost: 0.125, APIKeyQuotaCost: 0.125}
	log := &service.UsageLog{UserID: uid, APIKeyID: p.Key.ID, AccountID: account, GroupID: &group, RequestID: command.RequestID, Model: "test", Stream: true, ActualCost: 0.125, TotalCost: 0.125, RateMultiplier: 1, CreatedAt: start}
	for _, applied := range []bool{true, false} {
		result, e := billing.ApplyUsage(ctx, command, log)
		require.NoError(t, e)
		require.Equal(t, applied, result.Result.Applied)
	}
	usage, err := s.Resource(ctx, p, "", true, &start, &end)
	require.NoError(t, err)
	require.Equal(t, int64(1), usage["requests"])
	require.Equal(t, "0.1250000000", usage["app_actual_cost"])
	require.Equal(t, "12.21500000", usage["balance"])
	usage, err = s.Resource(ctx, p, "", true, nil, &start)
	require.NoError(t, err)
	require.Equal(t, int64(0), usage["requests"])
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {appString(t, results[1], "refresh_token")}}
	rotated, err := s.Token(ctx, "first", secret, refresh, false)
	require.NoError(t, err)
	_, err = s.Token(ctx, "first", secret, refresh, false)
	require.Error(t, err)
	_, err = s.Token(ctx, "first", secret, url.Values{"token": {appString(t, rotated, "access_token")}}, true)
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, appString(t, rotated, "access_token"))
	require.Error(t, err)
	_, err = s.Authenticate(ctx, access)
	require.NoError(t, err)
	grants, _, err := s.Grants(ctx, uid, "", 1, 20)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	grantID, ok := grants[0]["id"].(int64)
	require.True(t, ok)
	require.EqualError(t, s.Revoke(ctx, uid+1, "", grantID), "invalid_grant")
	require.EqualError(t, s.Revoke(ctx, 0, "second", grantID), "invalid_grant")
	pending := issue(true, false)
	require.NoError(t, s.Revoke(ctx, uid, "", grantID))
	_, err = s.Token(ctx, "first", secret, pending, false)
	require.EqualError(t, err, "invalid_grant")
	_, err = s.Authenticate(ctx, access)
	require.Error(t, err)
	require.Equal(t, 401, run("GET", "/v1/models", ""))
	appToken := access
	access = personal
	require.Equal(t, 204, run("POST", "/v1/responses", "test"))
	access = appToken
	refresh.Set("refresh_token", appString(t, results[0], "refresh_token"))
	_, err = s.Token(ctx, "first", secret, refresh, false)
	require.Error(t, err)
	back, err := s.Token(ctx, "first", secret, issue(true, true), false)
	require.NoError(t, err)
	count(1)
	_, err = conn.Exec(`UPDATE api_keys SET status='disabled' WHERE id=$1`, p.Key.ID)
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, appString(t, back, "access_token"))
	require.EqualError(t, err, "binding_disabled")
	status, _ := service.AppFailure(err)
	require.Equal(t, 409, status)
	issue(false, true)
	count(1)
	r.ClientID = "second"
	r.Scope = "profile"
	read, err := s.Token(ctx, "second", second, issue(true, false), false)
	require.NoError(t, err)
	require.NotContains(t, read, "refresh_token")
	count(1)
	ro, err := s.Authenticate(ctx, appString(t, read, "access_token"))
	require.NoError(t, err)
	_, err = s.Resource(ctx, ro, "", true, nil, nil)
	require.Error(t, err)
	r.Scope = scopes
	cfg.APIKeyCreate.MaxActivePerUser = 1
	_, err = s.Token(ctx, "second", second, issue(true, true), false)
	require.EqualError(t, err, "key_limit_reached")
	count(1)
	cfg.APIKeyCreate.MaxActivePerUser = 0
	another, err := s.Token(ctx, "second", second, issue(true, true), false)
	require.NoError(t, err)
	count(2)
	other, err := s.Authenticate(ctx, appString(t, another, "access_token"))
	require.NoError(t, err)
	usage, err = s.Resource(ctx, other, "", true, nil, nil)
	require.NoError(t, err)
	require.Equal(t, int64(0), usage["requests"])
	apps, total, err := s.Apps(ctx, 2, 1)
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	require.Len(t, apps, 1)
	var listed service.OAuthApp
	rawApp, ok := apps[0]["app"].(json.RawMessage)
	require.True(t, ok)
	require.NoError(t, json.Unmarshal(rawApp, &listed))
	require.Equal(t, "second", listed.ClientID)
	first, _, err := s.Apps(ctx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, int64(1), first[0]["requests"])
	require.Equal(t, "0.1250000000", first[0]["app_actual_cost"])
	_, err = conn.Exec(`UPDATE usage_logs SET created_at=now()-interval '8 days' WHERE api_key_id=$1`, p.Key.ID)
	require.NoError(t, err)
	first, _, err = s.Apps(ctx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, int64(0), first[0]["requests"])
	_, err = conn.Exec(`DELETE FROM usage_logs WHERE api_key_id=$1`, p.Key.ID)
	require.NoError(t, err)
	var used float64
	require.NoError(t, conn.QueryRow(`SELECT quota_used FROM api_keys WHERE id=$1`, p.Key.ID).Scan(&used))
	require.Equal(t, 0.125, used)
	require.NoError(t, conn.QueryRow(`INSERT INTO users(email,password_hash) VALUES('other@example.invalid','unused') RETURNING id`).Scan(&uid))
	token, err := s.Token(ctx, "second", second, issue(true, false), false)
	require.NoError(t, err)
	count(3)
	owner, err := s.Authenticate(ctx, appString(t, token, "access_token"))
	require.NoError(t, err)
	require.Equal(t, uid, owner.Key.UserID)
	require.NotEqual(t, owner.Key.ID, other.Key.ID)
	_, err = conn.Exec(`UPDATE groups SET subscription_type='subscription' WHERE id=$1`, group)
	require.NoError(t, err)
	_, err = s.Preview(ctx, uid, r)
	require.EqualError(t, err, "group_unavailable")
	var subID int64
	require.NoError(t, conn.QueryRow(`INSERT INTO user_subscriptions(user_id,group_id,starts_at,expires_at) VALUES($1,$2,now(),now()+interval '1 day') RETURNING id`, uid, group).Scan(&subID))
	owner, err = s.Authenticate(ctx, appString(t, token, "access_token"))
	require.NoError(t, err)
	usage, err = s.Resource(ctx, owner, "", true, nil, nil)
	require.NoError(t, err)
	require.Nil(t, usage["balance"])
	require.Contains(t, usage, "subscription")
	r.Scope = "balance:read usage:read"
	readOnly, err := s.Token(ctx, "second", second, issue(true, false), false)
	require.NoError(t, err)
	reader, err := s.Authenticate(ctx, appString(t, readOnly, "access_token"))
	require.NoError(t, err)
	require.False(t, reader.Allows("test"))
	profile, err = s.Resource(ctx, reader, "https://site.example", false, nil, nil)
	require.NoError(t, err)
	require.NotContains(t, profile, "default_model")
	require.NotContains(t, profile, "binding")
	usage, err = s.Resource(ctx, reader, "", true, nil, nil)
	require.NoError(t, err)
	require.Equal(t, "subscription", usage["billing_mode"])
	require.Nil(t, usage["balance"])
	r.Scope = scopes
	replacement, err := s.Save(ctx, "second", "rotate", a)
	require.NoError(t, err)
	code := issue(true, false)
	_, err = s.Token(ctx, "second", second, code, false)
	require.EqualError(t, err, "invalid_client")
	_, err = s.Token(ctx, "second", replacement, code, false)
	require.NoError(t, err)
	a.Status = "disabled"
	a.Icon = "builtin:brain:#0f766e"
	_, err = s.Save(ctx, "second", "update", a)
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, appString(t, token, "access_token"))
	require.EqualError(t, err, "app_disabled")
	a.Status = "active"
	_, err = s.Save(ctx, "second", "update", a)
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, appString(t, token, "access_token"))
	require.Error(t, err)
	issue(false, true)
	var newGroup int64
	require.NoError(t, conn.QueryRow(`INSERT INTO groups(name,platform) VALUES('app-new','openai') RETURNING id`).Scan(&newGroup))
	a.GroupID = newGroup
	a.Quota = 0.125
	_, err = s.Save(ctx, "second", "update", a)
	require.NoError(t, err)
	cfg.APIKeyCreate.MaxActivePerUser = 1
	moved, err := s.Token(ctx, "second", replacement, issue(true, true), false)
	require.NoError(t, err)
	movedOwner, err := s.Authenticate(ctx, appString(t, moved, "access_token"))
	require.NoError(t, err)
	require.Equal(t, newGroup, *movedOwner.Key.GroupID)
	require.NotEqual(t, owner.Key.ID, movedOwner.Key.ID)
	// An admitted stream settles after its key was retired and replaced.
	command.UserID, command.APIKeyID, command.RequestID = uid, owner.Key.ID, "late-stream"
	command.SubscriptionID, command.SubscriptionCost, command.BalanceCost = &subID, command.BalanceCost, 0
	log.UserID, log.APIKeyID, log.RequestID = uid, owner.Key.ID, command.RequestID
	log.SubscriptionID, log.BillingType = &subID, service.BillingTypeSubscription
	for _, applied := range []bool{true, false} {
		result, e := billing.ApplyUsage(ctx, command, log)
		require.NoError(t, e)
		require.Equal(t, applied, result.Result.Applied)
	}
	movedOwner, err = s.Authenticate(ctx, appString(t, moved, "access_token"))
	require.NoError(t, err)
	require.True(t, movedOwner.Key.IsQuotaExhausted())
	usage, err = s.Resource(ctx, movedOwner, "", true, nil, nil)
	require.NoError(t, err)
	require.Equal(t, int64(1), usage["requests"])
	require.Equal(t, "0.1250000000", usage["app_actual_cost"])
	require.Equal(t, "0.00000000", usage["balance"])
	var daily, weekly, monthly float64
	require.NoError(t, conn.QueryRow(`SELECT daily_usage_usd,weekly_usage_usd,monthly_usage_usd FROM user_subscriptions WHERE id=$1`, subID).Scan(&daily, &weekly, &monthly))
	require.Equal(t, []float64{0.125, 0.125, 0.125}, []float64{daily, weekly, monthly})
	_, err = conn.Exec(`UPDATE users SET status='disabled' WHERE id=$1`, uid)
	require.NoError(t, err)
	_, err = conn.Exec(`UPDATE users SET status='active' WHERE id=$1`, uid)
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, appString(t, moved, "access_token"))
	require.Error(t, err)
	_, err = s.Save(ctx, "second", "delete", a)
	require.NoError(t, err)
	_, err = s.Save(ctx, "", "create", a)
	require.EqualError(t, err, "client_exists")
}
