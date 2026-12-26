//go:build integration

package routes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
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
func TestProviderAccountsPostgres(t *testing.T) {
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
	var tables int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM pg_tables WHERE schemaname='public'").Scan(&tables))
	require.Zero(t, tables)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	require.NoError(t, repository.ApplyMigrations(ctx, db))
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
