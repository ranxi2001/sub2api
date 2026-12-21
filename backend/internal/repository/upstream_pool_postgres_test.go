package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type poolFakeTransport struct {
	service.HTTPUpstream
	deny  bool
	calls int
}

func (f *poolFakeTransport) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	if req.Method == http.MethodGet {
		body := `{"data":[{"id":"gpt-6.3-astra"}]}`
		if req.URL.Path != "/v1/models" {
			body = `{"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token","group_rate_multiplier":0.4,"resolved_rate_multiplier":0.4,"peak_rate_enabled":false,"effective_rate_multiplier":0.4,"group_id":17,"group_name":"remote-vip","group_description":"remote only","observed_at":"` + time.Now().UTC().Format(time.RFC3339Nano) + `"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	f.calls++
	b, _ := io.ReadAll(req.Body)
	code := 200
	body := "data: " + `{"type":"response.completed","response":{"status":"completed","output":[{"content":[{"type":"output_text","text":"OK"}]}]}}` + "\n\n"
	if f.deny && strings.Contains(string(b), "disabled") {
		code = 400
		body = `{"error":{"param":"reasoning.effort","message":"disabled is not supported"}}`
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// Opt-in only. Refuse any non-loopback or pre-existing database. This test
// applies real migrations to a disposable PostgreSQL cluster.
func TestUpstreamPoolPostgres(t *testing.T) {
	dsn := os.Getenv("SUB2API_POOL_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	var tables int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM pg_tables WHERE schemaname='public'").Scan(&tables))
	require.Zero(t, tables)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	require.NoError(t, ApplyMigrations(ctx, db))
	ent := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { require.NoError(t, ent.Close()) })
	accounts := NewAdminAccountRepository(ent, db, nil)
	groups := NewAdminGroupRepository(ent, db)
	cfg := &config.Config{}
	admin := service.NewAdminService(cfg, nil, groups, accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil, ent, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	fake := &poolFakeTransport{deny: true}
	tester := service.NewAccountTestService(accounts, nil, nil, nil, nil, fake, cfg, nil)
	probe := service.NewUpstreamBillingProbeService(accounts, tester, nil)
	probe.SetLeaderLock(nil, db)
	defer probe.Stop()
	mem := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mem.Addr()})
	t.Cleanup(func() { require.NoError(t, rc.Close()) })
	slots := service.NewConcurrencyService(NewConcurrencyCache(rc, 10, 60))
	reader, ok := accounts.(service.UpstreamPoolAccountReader)
	require.True(t, ok, "repository must implement upstream pool admission")
	slots.SetUpstreamPoolAccountReader(reader)
	p := &service.UpstreamPool{Name: "pool", BaseURL: "https://example.invalid", Kind: "sub2api", Concurrency: 2, CostFirst: true, UseGroupRate: true}
	rule := &service.PoolQualityRule{Enabled: true, Model: "gpt-6.3-astra", Mode: "persistent", Interval: 5, Failures: 2, Passes: 2, DailyLimit: 8}
	p.Lines = []service.UpstreamLine{{Platform: "openai", Name: "a", Secret: "fake-a", Concurrency: 2, Rule: rule}, {Platform: "openai", Name: "b", Secret: "fake-b", Concurrency: 2}}
	p.Lines[0].InitialModels = []string{"gpt-6.3-astra"}
	var channel int64
	require.NoError(t, db.QueryRow("INSERT INTO upstream_channels(code,name) VALUES('integration','integration') RETURNING id").Scan(&channel))
	require.NoError(t, probe.SavePool(service.WithInitialUpstreamChannel(ctx, channel), p, admin, slots))
	var bound int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM upstream_channel_bindings WHERE channel_id=$1", channel).Scan(&bound))
	require.Equal(t, 2, bound)
	require.Positive(t, p.ID)
	require.NoError(t, probe.SyncPool(ctx, p, nil))
	require.Equal(t, "remote-vip", p.Lines[0].RemoteGroup)
	require.Equal(t, "17", p.Lines[0].RemoteID)
	require.Equal(t, "a", p.Lines[0].Name)
	require.Equal(t, "ok", p.Lines[0].SyncStatus)
	quoteAccount, err := accounts.GetByID(ctx, p.Lines[0].AccountID)
	require.NoError(t, err)
	require.Equal(t, "a", quoteAccount.Name)
	require.True(t, quoteAccount.IsModelSupported("gpt-6.3-astra"))
	require.False(t, quoteAccount.IsModelSupported("gpt-6-luna"))
	quote, ok := quoteAccount.Extra["upstream_pool_quote"].(map[string]any)
	require.True(t, ok, "expected a persisted upstream quote")
	require.Equal(t, .4, quote["rate"])
	previewRows, err := probe.PreviewPool(ctx, p, 65535, "gpt-6.3-astra", "disabled", "/v1/responses", slots, nil)
	require.NoError(t, err)
	require.False(t, previewRows[0].Eligible)
	require.Equal(t, "persistent", previewRows[0].Evidence.Effort)
	require.Equal(t, .4, *previewRows[0].Cost)

	saved, err := probe.Pool(ctx, p.ID)
	require.NoError(t, err)
	encoded, _ := json.Marshal(saved)
	require.NotContains(t, string(encoded), "fake-")
	a, b := saved.Lines[0].AccountID, saved.Lines[1].AccountID
	require.NotEqual(t, a, b)
	dup := &service.UpstreamPool{Name: "second", BaseURL: p.BaseURL, Kind: p.Kind, Concurrency: 2, Lines: []service.UpstreamLine{{Name: "another import", Platform: "openai", Secret: "fake-a", Concurrency: 2}}}
	preview, err := probe.InspectPool(ctx, dup, nil)
	require.NoError(t, err)
	require.Equal(t, "conflict", preview[0].Status)
	require.ErrorContains(t, probe.SavePool(ctx, dup, admin, slots), "已有相同 Key")
	pools, err := probe.Pools(ctx, 0)
	require.NoError(t, err)
	require.Len(t, pools, 1)
	// A bind cannot observe zero Redis slots between a request reading
	// old membership and obtaining its lease, even across connections.
	locked, releaseLock, admitted := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		admitted <- reader.WithUpstreamPoolAdmission(ctx, b, func(*service.Account) error {
			close(locked)
			select {
			case <-releaseLock:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-locked:
	case e := <-admitted:
		t.Fatalf("could not hold admission lock: %v", e)
	case <-time.After(10 * time.Second):
		t.Fatal("admission lock timed out")
	}
	limited, stop := context.WithTimeout(ctx, 350*time.Millisecond)
	attempt := *saved
	attempt.Lines = attempt.Lines[:1]
	detachErr := probe.SavePool(limited, &attempt, admin, slots)
	stop()
	close(releaseLock)
	require.NoError(t, <-admitted)
	require.Error(t, detachErr)
	require.Equal(t, saved.Revision, attempt.Revision)
	first, err := slots.AcquireAccountSlot(ctx, a, 2)
	require.NoError(t, err)
	require.True(t, first.Acquired)
	second, err := slots.AcquireAccountSlot(ctx, b, 2)
	require.NoError(t, err)
	require.True(t, second.Acquired)
	third, err := slots.AcquireAccountSlot(ctx, a, 2)
	require.NoError(t, err)
	require.False(t, third.Acquired)
	require.NoError(t, probe.PopulatePool(ctx, saved, slots))
	require.NotNil(t, saved.InUse)
	require.Equal(t, 2, *saved.InUse)
	require.Equal(t, 1, saved.Lines[0].InUse)
	saved.Lines = saved.Lines[:1]
	require.Error(t, probe.SavePool(ctx, saved, admin, slots), "busy detach must roll back")
	first.ReleaseFunc()
	second.ReleaseFunc()
	// The ordinary account editor cannot inject, remove or overwrite
	// server-owned membership and limits from stale extra JSON.
	_, err = admin.UpdateAccount(ctx, a, &service.UpdateAccountInput{Extra: map[string]any{"upstream_pool_id": 996, "upstream_pool_concurrency": 999}})
	require.NoError(t, err)
	managed, err := accounts.GetByID(ctx, a)
	require.NoError(t, err)
	require.EqualValues(t, p.ID, managed.Extra["upstream_pool_id"])
	require.EqualValues(t, 2, managed.Extra["upstream_pool_concurrency"])
	for i := 0; i < 4; i++ {
		fake.deny = i < 2
		require.NoError(t, probe.CheckPool(ctx, p, a, "probe", admin, slots, false))
		account, err := accounts.GetByID(ctx, a)
		require.NoError(t, err)
		require.Equal(t, i == 1 || i == 2, service.UpstreamCapabilityBlocked(account, nil, "gpt-6.3-astra", "responses", "disabled"))
		require.False(t, service.UpstreamCapabilityBlocked(account, nil, "gpt-6.3-astra", "responses", "high"))
	}
	require.Error(t, probe.CheckPool(ctx, p, a, "probe", admin, slots, false))
	require.Equal(t, 8, fake.calls)
	require.Error(t, probe.SavePool(ctx, saved, admin, slots), "stale edit")
	p.Lines = p.Lines[:1]
	require.NoError(t, probe.SavePool(ctx, p, admin, slots))
	released, err := accounts.GetByID(ctx, b)
	require.NoError(t, err)
	require.NotContains(t, released.Extra, "upstream_pool_id")
	before := p.Revision
	p.Lines = append(p.Lines, service.UpstreamLine{Platform: "openai", Name: "dup", Concurrency: 1, Secret: "fake-a"})
	require.Error(t, probe.SavePool(ctx, p, admin, slots))
	still, err := probe.Pool(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, before, still.Revision)
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM accounts WHERE name='dup'").Scan(&count))
	require.Zero(t, count)
	// Deleting a child via the regular account editor must not leave a
	// permanent orphan that prevents the pool from being edited.
	require.NoError(t, accounts.Delete(ctx, a))
	still.Lines = nil
	require.NoError(t, probe.SavePool(ctx, still, admin, slots))
	var retained bool
	require.NoError(t, db.QueryRow("SELECT extra ? 'upstream_pool_id' FROM accounts WHERE id=$1", a).Scan(&retained))
	require.False(t, retained)
}
