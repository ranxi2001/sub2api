//go:build integration

package repository

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

func insertTestDelta(r *usageBillingRepository, key int64, amount float64, id string) error {
	ctx := context.Background()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = enqueueAPIKeyQuotaDelta(ctx, tx, key, amount, id, "test"); err != nil {
		return err
	}
	return tx.Commit()
}

func TestQuotaDeltaStormAndReplay(t *testing.T) {
	r, c, _, _ := durableBillingFixture(t)
	var g errgroup.Group
	g.SetLimit(32)
	for i := 0; i < 1024; i++ {
		g.Go(func() error { return insertTestDelta(r, c.APIKeyID, 0.01234567, fmt.Sprint(i%512)) })
	}
	require.NoError(t, g.Wait())
	for _, want := range []int{256, 256, 0} {
		n, err := r.FlushAPIKeyQuotaDeltas(context.Background(), nil)
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
	require.NoError(t, insertTestDelta(r, c.APIKeyID, 0.01234567, "0"))
	var exact bool
	require.NoError(t, r.db.QueryRow(`SELECT count(*)=512 AND bool_and(applied) AND sum(delta)=512*0.01234567 AND sum(delta)=k.quota_used FROM api_key_quota_delta_ledger l JOIN api_keys k ON k.id=l.api_key_id WHERE k.id=$1 GROUP BY k.quota_used`, c.APIKeyID).Scan(&exact))
	require.True(t, exact)
}

func TestQuotaDeltaTransitionsAndRetention(t *testing.T) {
	r, c, _, _ := durableBillingFixture(t)
	ctx := context.Background()
	var key string
	require.NoError(t, r.db.QueryRow(`UPDATE api_keys SET quota=2 WHERE id=$1 RETURNING key`, c.APIKeyID).Scan(&key))
	var statuses []string
	spy := quotaAuthSpy{invalidate: func(got string) {
		require.Equal(t, key, got)
		var status string
		require.NoError(t, r.db.QueryRow(`SELECT status FROM api_keys WHERE id=$1`, c.APIKeyID).Scan(&status))
		statuses = append(statuses, status)
	}}
	for i, delta := range []float64{1, 1, 1, -2} {
		require.NoError(t, insertTestDelta(r, c.APIKeyID, delta, fmt.Sprint(i)))
		n, err := r.FlushAPIKeyQuotaDeltas(ctx, spy)
		require.NoError(t, err)
		require.Equal(t, 1, n)
	}
	require.Equal(t, []string{service.StatusAPIKeyActive, service.StatusAPIKeyQuotaExhausted, service.StatusAPIKeyQuotaExhausted, service.StatusAPIKeyActive}, statuses)
	require.NoError(t, insertTestDelta(r, c.APIKeyID, 1, "pending"))
	_, err := r.db.Exec(`UPDATE api_key_quota_delta_ledger SET applied_at=now()-interval '91 days' WHERE idempotency_key IN ('0','pending')`)
	require.NoError(t, err)
	require.NoError(t, r.cleanupQuotaDeltas(ctx))
	var remaining string
	require.NoError(t, r.db.QueryRow(`SELECT string_agg(idempotency_key,',' ORDER BY id) FROM api_key_quota_delta_ledger`).Scan(&remaining))
	require.Equal(t, "1,2,3,pending", remaining)
}

func TestQuotaDeltaKillRestart(t *testing.T) {
	if os.Getenv("QUOTA_FLUSH_CHILD") == "1" {
		r := &usageBillingRepository{db: integrationDB}
		n, err := r.FlushAPIKeyQuotaDeltas(context.Background(), nil)
		require.NoError(t, err)
		require.Equal(t, 3, n)
		return
	}
	r, c, _, _ := durableBillingFixture(t)
	for i := 1; i <= 3; i++ {
		require.NoError(t, insertTestDelta(r, c.APIKeyID, float64(i), fmt.Sprint(i)))
	}
	_, err := r.db.Exec(`CREATE FUNCTION pause_delta() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF NEW.idempotency_key='2' THEN PERFORM pg_sleep(2); END IF; RETURN NEW; END $$;
 CREATE TRIGGER pause_delta BEFORE UPDATE ON api_key_quota_delta_ledger FOR EACH ROW EXECUTE FUNCTION pause_delta()`)
	require.NoError(t, err)
	var name string
	require.NoError(t, r.db.QueryRow("SELECT current_database()").Scan(&name))
	dsn, err := url.Parse(integrationPostgresDSN)
	require.NoError(t, err)
	dsn.Path = "/" + name
	child := func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestQuotaDeltaKillRestart$")
		cmd.Env = append(os.Environ(), "QUOTA_FLUSH_CHILD=1", "SUB2API_TEST_POSTGRES_DSN="+dsn.String(), "SUB2API_TEST_REDIS_URL=redis://"+integrationRedis.Options().Addr)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd
	}
	cmd := child()
	require.NoError(t, cmd.Start())
	defer cmd.Process.Kill()
	require.Eventually(t, func() bool {
		var paused bool
		return r.db.QueryRow(`SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event='PgSleep')`).Scan(&paused) == nil && paused
	}, 15*time.Second, 10*time.Millisecond)
	require.NoError(t, cmd.Process.Kill())
	require.Error(t, cmd.Wait())
	_, err = r.db.Exec(`DROP TRIGGER pause_delta ON api_key_quota_delta_ledger`)
	require.NoError(t, err)
	check := func(used, count int) {
		var got, n int
		require.NoError(t, r.db.QueryRow(`SELECT quota_used::int,(SELECT count(*) FROM api_key_quota_delta_ledger WHERE applied) FROM api_keys WHERE id=$1`, c.APIKeyID).Scan(&got, &n))
		require.Equal(t, used, got)
		require.Equal(t, count, n)
	}
	check(0, 0)
	require.NoError(t, child().Run())
	check(6, 3)
}

func TestQuotaDeltaProviderInvalidatesAuth(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrapped=%t", wrapped), func(t *testing.T) {
			r, c, _, _ := durableBillingFixture(t)
			var key string
			require.NoError(t, r.db.QueryRow(`UPDATE api_keys SET quota=1 WHERE id=$1 RETURNING key`, c.APIKeyID).Scan(&key))
			require.NoError(t, insertTestDelta(r, c.APIKeyID, 1, "provider"))
			calls := make(chan string, 1)
			spy := quotaAuthSpy{invalidate: func(got string) { calls <- got }}
			var billing service.UsageBillingRepository = r
			if wrapped {
				lanes := service.NewUsageBillingLaneCombiner(r)
				defer lanes.Stop()
				billing = service.ProvideUsageBillingRepository(lanes)
			}
			pool := service.ProvideUsageRecordWorkerPool(&config.Config{}, billing, nil, spy, nil)
			defer pool.Stop()
			select {
			case got := <-calls:
				require.Equal(t, key, got)
			case <-time.After(5 * time.Second):
				t.Fatal("provider did not forward auth invalidation")
			}

			var used, status string
			require.NoError(t, r.db.QueryRow(`SELECT quota_used::text,status FROM api_keys WHERE id=$1`, c.APIKeyID).Scan(&used, &status))
			require.Equal(t, "1.00000000", used)
			require.Equal(t, service.StatusAPIKeyQuotaExhausted, status)
			var applied bool
			require.NoError(t, r.db.QueryRow(`SELECT applied FROM api_key_quota_delta_ledger WHERE api_key_id=$1 AND idempotency_key='provider'`, c.APIKeyID).Scan(&applied))
			require.True(t, applied)
		})
	}
}
