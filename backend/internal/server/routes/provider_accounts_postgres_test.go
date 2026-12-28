//go:build integration

package routes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Applies every migration to an empty database. CI starts a container; set
// SUB2API_PROVIDER_TEST_DSN to use an empty loopback database instead.
func providerPostgres(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("SUB2API_PROVIDER_TEST_DSN")
	if dsn == "" {
		start, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		defer stop()
		container, err := tcpostgres.Run(start, "postgres:16-alpine", tcpostgres.WithDatabase("provider_accounts"), tcpostgres.WithUsername("fixture"), tcpostgres.WithPassword("synthetic-fixture-only"), tcpostgres.BasicWaitStrategies())
		require.NoError(t, err)
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = container.Terminate(cleanup)
		})
		dsn, err = container.ConnectionString(start, "sslmode=disable")
		require.NoError(t, err)
	} else {
		u, err := url.Parse(dsn)
		require.NoError(t, err)
		require.Equal(t, "127.0.0.1", u.Hostname())
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	// A listening Docker port can briefly precede a usable PostgreSQL session.
	require.Eventually(t, func() bool {
		pingCtx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		return db.PingContext(pingCtx) == nil
	}, 15*time.Second, 200*time.Millisecond, "PostgreSQL must accept connections before inspecting the schema")
	var tables int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM pg_tables WHERE schemaname='public'").Scan(&tables))
	require.Zero(t, tables)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	require.NoError(t, repository.ApplyMigrations(ctx, db))
	return db
}

func TestProviderAccountsPostgres(t *testing.T) {
	db := providerPostgres(t)
	ctx := t.Context()
	ent := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { require.NoError(t, ent.Close()) })
	accounts := repository.NewAdminAccountRepository(ent, db, nil)
	adminService := service.NewAdminService(&config.Config{}, nil, repository.NewAdminGroupRepository(ent, db), accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil, ent, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	mem := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mem.Addr()})
	t.Cleanup(func() { require.NoError(t, rc.Close()) })
	slots := service.NewConcurrencyService(repository.NewConcurrencyCache(rc, 10, 60))
	limits, ok := accounts.(service.ProviderLimitReader)
	require.True(t, ok)
	slots.SetProviderLimitReader(limits)
	members, ok := accounts.(service.ProviderAccountRepository)
	require.True(t, ok)

	channels := admin.NewChannelHandler(service.NewChannelService(repository.NewChannelRepository(db), nil, nil, nil, nil), nil, nil)
	h := admin.NewAccountHandler(adminService, nil, nil, nil, nil, nil, nil, nil, nil, slots, nil, nil, nil, nil)
	h.SetProviderAccounts(members)
	h.SetMatureProviderCatalog(channels)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/providers", channels.MutateMatureProvider)
	r.PUT("/providers/:id", channels.MutateMatureProvider)
	r.DELETE("/providers/:id", channels.MutateMatureProvider)
	r.GET("/providers/usage", h.ProviderUsage)
	r.POST("/providers/:id/accounts", h.AddProviderAccounts)
	r.DELETE("/providers/:id/accounts/:account_id", h.RemoveProviderAccount)
	call := func(method, path, body string, out any) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, 200, w.Code, "%s %s: %s", method, path, w.Body.String())
		envelope := struct {
			Data any `json:"data"`
		}{out}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
		return w.Body.String()
	}
	type provider struct {
		ID             int64 `json:"id"`
		Revision       int64 `json:"revision"`
		MaxConcurrency *int  `json:"max_concurrency"`
	}
	const site = `"site_type":"newapi","base_url":"https://provider.example.com"`
	var first, second provider
	call("POST", "/providers", `{"name":"first",`+site+`,"max_concurrency":3}`, &first)
	call("POST", "/providers", `{"name":"second",`+site+`}`, &second)
	require.Equal(t, 3, *first.MaxConcurrency)
	require.Nil(t, second.MaxConcurrency)

	// An account created by hand before the provider existed.
	manual, err := adminService.CreateAccount(ctx, &service.CreateAccountInput{Name: "manual", Platform: "openai", Type: "apikey", Concurrency: 5, SkipDefaultGroupBind: true,
		Credentials: map[string]any{"api_key": "sk-manual", "base_url": "https://provider.example.com/"}})
	require.NoError(t, err)

	type results struct {
		Items []struct {
			Status    string `json:"status"`
			AccountID int64  `json:"account_id"`
			Reason    string `json:"reason"`
		} `json:"items"`
	}
	var added results
	body := call("POST", fmt.Sprintf("/providers/%d/accounts", first.ID), `{"platform":"openai","items":[
		{"name":"luna","api_key":"sk-luna","concurrency":2},{"name":"astra","api_key":"sk-astra"},
		{"name":"luna again","api_key":" sk-luna "},{"name":"adopt","api_key":"sk-manual"}]}`, &added)
	require.NotContains(t, body, "sk-", "responses must not repeat keys")
	statuses := []string{}
	for _, item := range added.Items {
		statuses = append(statuses, item.Status)
	}
	require.Equal(t, []string{"created", "created", "member", "linked"}, statuses)
	luna, astra := added.Items[0].AccountID, added.Items[1].AccountID
	require.Equal(t, luna, added.Items[2].AccountID)
	require.Equal(t, manual.ID, added.Items[3].AccountID)
	saved, err := accounts.GetByID(ctx, astra)
	require.NoError(t, err)
	require.Equal(t, 3, saved.Concurrency, "a blank limit defaults to the provider's")

	var stolen results
	call("POST", fmt.Sprintf("/providers/%d/accounts", second.ID), `{"platform":"openai","items":[{"name":"x","api_key":"sk-luna"},{"name":"own","api_key":"sk-own"}]}`, &stolen)
	require.Equal(t, "failed", stolen.Items[0].Status)
	require.Equal(t, "PROVIDER_ACCOUNT_ELSEWHERE", stolen.Items[0].Reason)
	require.Equal(t, luna, stolen.Items[0].AccountID)
	require.Equal(t, "created", stolen.Items[1].Status, "one refused key does not stop the others")

	acquire := func(id int64) (func(), bool) {
		t.Helper()
		got, err := slots.AcquireAccountSlot(ctx, id, 10)
		require.NoError(t, err)
		return got.ReleaseFunc, got.Acquired
	}
	r1, ok1 := acquire(luna)
	_, ok2 := acquire(astra)
	_, ok3 := acquire(manual.ID)
	require.True(t, ok1 && ok2 && ok3)
	_, ok = acquire(astra)
	require.False(t, ok, "three requests fill the provider although astra alone allows three")
	_, ok = acquire(stolen.Items[1].AccountID)
	require.True(t, ok, "another login on the same site is independent")

	type usage struct {
		Items []struct {
			ProviderID int64 `json:"provider_id"`
			InUse      *int  `json:"in_use"`
			Accounts   []struct {
				ID    int64 `json:"id"`
				InUse int   `json:"in_use"`
			} `json:"accounts"`
		} `json:"items"`
	}
	var seen usage
	call("GET", fmt.Sprintf("/providers/usage?ids=%d,%d", first.ID, second.ID), "", &seen)
	require.Equal(t, 3, *seen.Items[0].InUse)
	require.Len(t, seen.Items[0].Accounts, 3)
	require.Equal(t, 1, seen.Items[0].Accounts[1].InUse)
	require.Equal(t, 1, *seen.Items[1].InUse, "a provider without a limit still shows its load")

	// Raising the limit applies to the next request on this node.
	call("PUT", fmt.Sprintf("/providers/%d", first.ID), fmt.Sprintf(`{"name":"first",%s,"max_concurrency":4,"revision":%d}`, site, first.Revision), &first)
	_, ok = acquire(astra)
	require.True(t, ok)
	_, ok = acquire(astra)
	require.False(t, ok)
	r1()

	// A client that does not know the field must not remove the limit; zero does.
	call("PUT", fmt.Sprintf("/providers/%d", first.ID), fmt.Sprintf(`{"name":"renamed",%s,"revision":%d}`, site, first.Revision), &first)
	require.Equal(t, 4, *first.MaxConcurrency)
	call("PUT", fmt.Sprintf("/providers/%d", first.ID), fmt.Sprintf(`{"name":"first",%s,"max_concurrency":0,"revision":%d}`, site, first.Revision), &first)
	require.Nil(t, first.MaxConcurrency)
	call("PUT", fmt.Sprintf("/providers/%d", first.ID), fmt.Sprintf(`{"name":"first",%s,"max_concurrency":4,"revision":%d}`, site, first.Revision), &first)

	// An imported key belongs to its provider without an explicit row.
	imported, err := adminService.CreateAccount(ctx, &service.CreateAccountInput{Name: "imported", Platform: "openai", Type: "apikey", Concurrency: 5, SkipDefaultGroupBind: true,
		Credentials: map[string]any{"api_key": "sk-imported", "base_url": "https://provider.example.com"},
		Extra:       map[string]any{"provider_binding": map[string]any{"provider_id": first.ID, "key_id": "41", "group_name": "vip"}}})
	require.NoError(t, err)
	list, err := members.ListProviderMembers(ctx, []int64{first.ID})
	require.NoError(t, err)
	require.Len(t, list, 4)
	require.Equal(t, "vip", list[3].RemoteGroup)
	// Moving it out must hold even though its provenance still names the provider.
	call("DELETE", fmt.Sprintf("/providers/%d/accounts/%d", first.ID, imported.ID), "", nil)
	list, err = members.ListProviderMembers(ctx, []int64{first.ID})
	require.NoError(t, err)
	require.Len(t, list, 3)
	require.ErrorIs(t, members.DetachProviderAccount(ctx, first.ID, imported.ID), service.ErrAccountNotFound)

	call("DELETE", fmt.Sprintf("/providers/%d", first.ID), fmt.Sprintf(`{"revision":%d,"confirm":true}`, first.Revision), nil)
	rows, err := limits.ListProviderAccountLimits(ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	_, err = accounts.GetByID(ctx, luna)
	require.NoError(t, err, "deleting a provider keeps its accounts")
	_, ok = acquire(luna)
	require.True(t, ok)
}

func TestProviderKeyConnectionPostgres(t *testing.T) {
	db := providerPostgres(t)
	ent := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { require.NoError(t, ent.Close()) })
	accounts := repository.NewAdminAccountRepository(ent, db, nil)
	cfg := &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{AllowInsecureHTTP: true}}}
	adminService := service.NewAdminService(cfg, nil, repository.NewAdminGroupRepository(ent, db), accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil, ent, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	mem := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mem.Addr()})
	defer rc.Close()
	slots := service.NewConcurrencyService(repository.NewConcurrencyCache(rc, 10, 60))
	slots.SetProviderLimitReader(accounts.(service.ProviderLimitReader))
	channels := admin.NewChannelHandler(service.NewChannelService(repository.NewChannelRepository(db), nil, nil, nil, nil), nil, nil)
	probeTransport := repository.NewHTTPUpstream(cfg)
	accountTester := service.NewAccountTestService(accounts, nil, nil, nil, nil, probeTransport, cfg, nil)
	h := admin.NewAccountHandler(adminService, nil, nil, nil, nil, nil, nil, nil, accountTester, slots, nil, nil, nil, nil)
	h.SetUpstreamBillingProbeService(service.NewUpstreamBillingProbeService(accounts, accountTester, nil))
	h.SetProviderAccounts(accounts.(service.ProviderAccountRepository))

	// A worker started by the channel handler must leave due key-mode rows
	// untouched until routing has provided its complete set of dependencies.
	ctx := t.Context()
	var due int64
	err := db.QueryRowContext(ctx, `INSERT INTO mature_providers(name,site_type,auth_mode,base_url,refresh_interval_seconds)
	 VALUES('pending probe','other','key','http://127.0.0.1:1',300) RETURNING id`).Scan(&due)
	require.NoError(t, err)
	claimed, err := channels.RefreshDueMatureProvider(ctx)
	require.NoError(t, err)
	require.False(t, claimed)
	_, err = db.ExecContext(ctx, `DELETE FROM mature_providers WHERE id=$1`, due)
	require.NoError(t, err)
	ready := make(chan error, 1)
	go func() {
		_, err := channels.RefreshDueMatureProvider(ctx)
		ready <- err
	}()
	h.SetMatureProviderCatalog(channels)
	require.NoError(t, <-ready)

	const sampleKey = "fixture-api-key-94721"
	const importedKey = "fixture-existing-key"
	const replacementKey = "fixture-replaced-key"
	var hideRemoteGroup atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status":
			http.NotFound(w, r)
		case "/api/v1/settings/public":
			if r.Header.Get("Authorization") != "" {
				t.Error("public request contained authorization")
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"site_name":"Fixture","registration_enabled":false}}`)
		case "/v1/sub2api/billing":
			if hideRemoteGroup.Load() {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token","group_name":"gpt-pro","group_rate_multiplier":0.8,"resolved_rate_multiplier":0.8,"peak_rate_enabled":false,"effective_rate_multiplier":0.8,"observed_at":"2026-07-13T01:00:00Z"}`)
		case "/v1/usage":
			balance := 52
			switch r.Header.Get("Authorization") {
			case "Bearer " + importedKey:
				balance = 67
			case "Bearer " + replacementKey:
				balance = 61
			}
			_, _ = fmt.Fprintf(w, `{"isValid":true,"mode":"quota_limited","remaining":5,"wallet_balance":%d,"usage":{"today":{"actual_cost":8.3},"total":{"actual_cost":12.5}}}`, balance)
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-5"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/providers", channels.ListMatureProviders)
	r.GET("/providers/:id", channels.GetMatureProvider)
	r.POST("/providers", channels.MutateMatureProvider)
	r.PUT("/providers/:id", channels.MutateMatureProvider)
	r.POST("/providers/:id/refresh", channels.RefreshMatureProvider)
	r.POST("/providers/inspect", h.InspectProvider)
	r.GET("/providers/discover", h.DiscoverProviderAccounts)
	r.POST("/providers/:id/accounts", h.AddProviderAccounts)
	r.POST("/providers/:id/accounts/import", h.ImportProviderAccounts)
	r.GET("/providers/usage", h.ProviderUsage)
	call := func(method, path string, payload, output any) string {
		t.Helper()
		body, err := json.Marshal(payload)
		require.NoError(t, err)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, "%s %s: %s", method, path, w.Body.String())
		require.NotContains(t, w.Body.String(), sampleKey)
		require.NotContains(t, w.Body.String(), replacementKey)
		if output != nil {
			result := struct {
				Data any `json:"data"`
			}{output}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		}
		return w.Body.String()
	}
	var provider service.MatureProvider
	call("POST", "/providers", map[string]any{"name": "Fixture relay", "auth_mode": "key", "base_url": upstream.URL + "/v1/", "max_concurrency": 400}, &provider)
	require.Equal(t, service.ProviderSiteSub2API, provider.SiteType)
	require.Equal(t, upstream.URL, provider.BaseURL)
	require.Equal(t, 300, provider.RefreshIntervalSeconds)
	root := fmt.Sprintf("/providers/%d", provider.ID)
	inspected := call("POST", "/providers/inspect", map[string]any{
		"provider_id": provider.ID, "base_url": "https://ignored.invalid",
		"rows": []map[string]any{{"ref": "one", "api_key": sampleKey}},
	}, nil)
	require.Contains(t, inspected, `"balance":52`)
	require.Contains(t, inspected, `"group":"gpt-pro"`)
	require.Contains(t, inspected, `"rate":0.8`)
	hideRemoteGroup.Store(true)

	type accountResult struct {
		Status string `json:"status"`
		ID     int64  `json:"account_id"`
	}
	var added struct{ Items []accountResult }
	payload := map[string]any{"items": []map[string]any{
		{"name": "first", "api_key": sampleKey, "platform": "openai", "remote_group": "saved-choice", "remote_rate": 1.25},
		{"name": "second", "api_key": sampleKey, "platform": "anthropic"},
		{"name": "invalid", "api_key": sampleKey, "platform": "missing"},
		{"name": "same platform", "api_key": sampleKey, "platform": "openai"},
	}}
	call("POST", root+"/accounts", payload, &added)
	require.Len(t, added.Items, 4)
	require.Equal(t, "created", added.Items[0].Status)
	require.Equal(t, "created", added.Items[1].Status)
	require.Equal(t, "failed", added.Items[2].Status)
	require.Equal(t, "member", added.Items[3].Status)
	require.Equal(t, added.Items[0].ID, added.Items[3].ID)
	first, second := added.Items[0].ID, added.Items[1].ID
	loaded, err := accounts.GetByID(ctx, first)
	require.NoError(t, err)
	require.Equal(t, 400, loaded.Concurrency)
	imported, err := adminService.CreateAccount(ctx, &service.CreateAccountInput{Name: "existing", Platform: "grok", Type: "apikey", Concurrency: 55, SkipDefaultGroupBind: true,
		Credentials: map[string]any{"base_url": upstream.URL + "/v1", "api_key": importedKey}})
	require.NoError(t, err)
	discovered := call("GET", "/providers/discover", nil, nil)
	require.Contains(t, discovered, `"name":"existing"`)
	require.NotContains(t, discovered, "fixture-existing-key")
	call("POST", root+"/accounts/import", map[string]any{"account_ids": []int64{imported.ID}, "follow_limit": true}, &added)
	require.Len(t, added.Items, 1)
	require.Equal(t, "linked", added.Items[0].Status)

	revision := provider.Revision
	call("POST", root+"/refresh", map[string]any{"revision": revision}, &provider)
	require.Equal(t, revision, provider.Revision)
	require.NotNil(t, provider.Metrics.Balance)
	require.Equal(t, 52.0, *provider.Metrics.Balance)
	require.Equal(t, 16.6, *provider.Metrics.TodaySpend, "same key across platforms is counted once")
	usageURI := "/providers/usage?ids=" + fmt.Sprint(provider.ID)
	require.Contains(t, call("GET", usageURI, nil, nil), `"group":"saved-choice"`)

	_, err = db.ExecContext(ctx, `UPDATE mature_providers SET next_refresh_at=NOW() WHERE id=$1`, provider.ID)
	require.NoError(t, err)
	claimed, err = channels.RefreshDueMatureProvider(ctx)
	require.NoError(t, err)
	require.True(t, claimed)
	var refreshedAt time.Time
	var refreshedRevision int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT observed_at,revision FROM mature_providers WHERE id=$1`, provider.ID).Scan(&refreshedAt, &refreshedRevision))
	require.NotNil(t, provider.ObservedAt)
	require.True(t, refreshedAt.After(*provider.ObservedAt))
	require.Equal(t, revision, refreshedRevision, "background refresh must preserve an open edit form's revision")

	customLimit := 110
	_, err = adminService.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{second}, Concurrency: &customLimit})
	require.NoError(t, err)
	call("PUT", root, map[string]any{"name": provider.Name, "auth_mode": "key", "base_url": upstream.URL, "max_concurrency": 200, "revision": revision}, &provider)
	require.Equal(t, revision+1, provider.Revision)
	for id, limit := range map[int64]int{first: 200, second: 110, imported.ID: 200} {
		account, err := accounts.GetByID(ctx, id)
		require.NoError(t, err)
		require.Equal(t, limit, account.Concurrency)
	}

	replacement := &service.UpdateAccountInput{Credentials: map[string]any{"api_key": replacementKey, "base_url": upstream.URL}}
	_, err = adminService.UpdateAccount(ctx, first, replacement)
	require.NoError(t, err)
	var usage struct {
		Items []struct{ Accounts []service.ProviderMember }
	}
	call("GET", usageURI, nil, &usage)
	require.Len(t, usage.Items, 1)
	require.Len(t, usage.Items[0].Accounts, 3)
	for _, account := range usage.Items[0].Accounts {
		if account.AccountID == first {
			require.Nil(t, account.Observation)
		} else {
			require.NotNil(t, account.Observation)
		}
	}

	_, err = adminService.UpdateAccount(ctx, second, replacement)
	require.NoError(t, err)
	var catalog service.MatureProviderPage
	var detail service.MatureProvider
	call("GET", "/providers", nil, &catalog)
	call("GET", root, nil, &detail)
	require.Len(t, catalog.Items, 1)
	for _, item := range []service.MatureProvider{catalog.Items[0], detail} {
		require.NotNil(t, item.Metrics.Balance)
		require.Equal(t, 67.0, *item.Metrics.Balance, "rotated keys' old lower wallet reading must no longer be counted")
		require.Nil(t, item.Metrics.TodaySpend)
	}

	call("POST", root+"/refresh", map[string]any{"revision": provider.Revision}, &provider)
	usage.Items = nil
	call("GET", usageURI, nil, &usage)
	require.Len(t, usage.Items, 1)
	require.Len(t, usage.Items[0].Accounts, 3)
	for _, account := range usage.Items[0].Accounts {
		if account.AccountID == first {
			require.NotNil(t, account.Observation)
			require.Empty(t, account.Observation.Group)
			require.Nil(t, account.Observation.Rate)
			require.NotNil(t, account.Observation.Balance)
			require.Equal(t, 61.0, *account.Observation.Balance)
		}
	}
}
