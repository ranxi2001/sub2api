//go:build integration

package repository

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/poolguard"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestPoolGuardPostgresSharedPauseAndExplicitRecovery(t *testing.T) {
	ctx := context.Background()
	var id int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO accounts(name,platform,type,status,schedulable,credentials,extra) VALUES('pool-guard-fixture','anthropic','apikey','active',true,'{"pool_mode":true,"pool_error_guard":{"enabled":true,"threshold_percent":90,"window_minutes":5,"min_samples":20}}','{}') RETURNING id`).Scan(&id))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM scheduler_outbox WHERE account_id=$1`, id)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM account_auto_config_events WHERE account_id=$1`, id)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, id)
	})
	srv := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer func() { _ = rdb.Close() }()
	repo := newAccountRepositoryWithSQL(testEntClient(t), integrationDB, nil)
	first := newAccountPoolErrorGuard(integrationDB, rdb, "fixture", repo)
	second := newAccountPoolErrorGuard(integrationDB, rdb, "fixture", repo)
	second.collectOnly = true
	for i := 0; i < 19; i++ {
		g := first
		if i%2 == 0 {
			g = second
		}
		done := g.begin(ctx, id)
		require.NotNil(t, done)
		done(poolguard.Outcome{Known: true, Failed: i < 18})
	}
	a, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, a.IsSchedulable(), "19 samples are insufficient")
	staleEditor := *a
	stale, err := first.load(ctx, id)
	require.NoError(t, err)
	done := second.begin(ctx, id)
	require.NotNil(t, done)
	done(poolguard.Outcome{Known: true, Failed: false})
	first.evaluate(ctx) // only the gateway received the threshold-crossing response
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, service.StatusError, a.Status)
	require.False(t, a.IsSchedulable())
	require.True(t, a.Schedulable, "preserve manual scheduling switch")
	require.Contains(t, a.ErrorMessage, "90.00% (18/20)")
	staleEditor.Name = "pool-guard-edited"
	require.NoError(t, repo.Update(ctx, &staleEditor))
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, service.StatusError, a.Status)
	require.True(t, a.Schedulable)
	var events int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM account_auto_config_events WHERE account_id=$1 AND kind='pool_error_rate_paused'`, id).Scan(&events))
	require.Equal(t, 1, events)
	require.NoError(t, repo.ClearError(ctx, id))
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, a.IsSchedulable())
	// Late results on multiple nodes must not undo an explicit recovery.
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- first.pause(ctx, id, stale, poolguard.Evidence{Ready: true, Total: 20, Failures: 20})
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, a.IsSchedulable())
	fresh := newAccountPoolErrorGuard(integrationDB, rdb, "fixture", repo)
	current, err := fresh.load(ctx, id)
	require.NoError(t, err)
	require.NotEqual(t, stale.version, current.version)
	e, err := fresh.store.Snapshot(ctx, id, current.version, 5)
	require.NoError(t, err)
	require.Zero(t, e.Total)
	require.NoError(t, repo.SetSchedulable(ctx, id, false))
	require.NoError(t, repo.ClearError(ctx, id))
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.False(t, a.Schedulable, "clear error cannot reopen a manual pause")
}

// Fail the gateway's Redis connection independently of the evaluator's healthy
// connection. This also covers a record failure whose gap publication fails.
type poolGuardFailingRedis struct {
	redis.UniversalClient
	calls, failAt int
	persistent    bool
}

func (r *poolGuardFailingRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	r.calls++
	if r.calls == r.failAt || (r.persistent && r.calls > r.failAt) {
		return redis.NewCmdResult(nil, errors.New("isolated gateway Redis failure"))
	}
	return r.UniversalClient.Eval(ctx, script, keys, args...)
}

type poolGuardBlockedRedis struct {
	redis.UniversalClient
	once             sync.Once
	entered, release chan struct{}
}

func (r *poolGuardBlockedRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	// Block the batch after the shared publication fence has been acknowledged.
	if len(keys) > 0 && strings.HasSuffix(keys[0], ":gaps") {
		r.once.Do(func() {
			close(r.entered)
			<-r.release
		})
	}
	return r.UniversalClient.Eval(ctx, script, keys, args...)
}

func TestPoolGuardGatewayGapsFenceBackgroundEvaluationAndRecover(t *testing.T) {
	for _, scenario := range []string{"begin_queue_full", "completion_queue_full", "load_failure", "prepare_failure", "record_and_gap_failure", "snapshot_failure", "gap_overflow"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			var id int64
			require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO accounts(name,platform,type,status,schedulable,credentials,extra) VALUES('pool-gap-fixture','openai','apikey','active',true,'{"pool_mode":true,"pool_error_guard":{"enabled":true,"threshold_percent":100,"window_minutes":5,"min_samples":2}}','{}') RETURNING id`).Scan(&id))
			t.Cleanup(func() {
				_, _ = integrationDB.ExecContext(ctx, `DELETE FROM scheduler_outbox WHERE account_id=$1`, id)
				_, _ = integrationDB.ExecContext(ctx, `DELETE FROM account_auto_config_events WHERE account_id=$1`, id)
				_, _ = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, id)
			})
			srv := miniredis.RunT(t)
			now := time.Now()
			srv.SetTime(now)
			writer := redis.NewClient(&redis.Options{Addr: srv.Addr()})
			reader := redis.NewClient(&redis.Options{Addr: srv.Addr()})
			t.Cleanup(func() { _ = writer.Close() })
			t.Cleanup(func() { _ = reader.Close() })
			gateway := newAccountPoolErrorGuard(integrationDB, writer, t.Name(), nil)
			gateway.collectOnly = true
			main := newAccountPoolErrorGuard(integrationDB, reader, t.Name(), nil)
			record := func(g *accountPoolErrorGuard) {
				done := g.begin(ctx, id)
				require.NotNil(t, done)
				done(poolguard.Outcome{Known: true, Failed: true})
			}
			// The gateway alone has enough failures to breach the policy. The
			// missing observation must fence this already populated window.
			record(gateway)
			record(gateway)
			a, err := main.load(ctx, id)
			require.NoError(t, err)
			fill := func() {
				for i := 0; i < cap(gateway.slots); i++ {
					gateway.slots <- struct{}{}
				}
			}
			drain := func() {
				for len(gateway.slots) > 0 {
					<-gateway.slots
				}
			}
			switch scenario {
			case "begin_queue_full":
				fill()
				require.Nil(t, gateway.begin(ctx, id))
				drain()
			case "completion_queue_full":
				done := gateway.begin(ctx, id)
				require.NotNil(t, done)
				fill()
				done(poolguard.Outcome{Known: true, Failed: true})
				drain()
			case "load_failure":
				failingDB, mock, err := sqlmock.New()
				require.NoError(t, err)
				t.Cleanup(func() { _ = failingDB.Close() })
				gateway.db = failingDB
				gateway.cache = map[int64]poolGuardAccount{}
				mock.ExpectQuery("SELECT COALESCE").WithArgs(id).WillReturnError(errors.New("account load unavailable"))
				require.Nil(t, gateway.begin(ctx, id))
				require.NoError(t, mock.ExpectationsWereMet())
				gateway.db = integrationDB
			case "prepare_failure", "record_and_gap_failure", "snapshot_failure":
				failAt := 1
				if scenario == "record_and_gap_failure" {
					failAt = 2 // prepare succeeds, then all gateway writes fail
				} else if scenario == "snapshot_failure" {
					failAt = 3 // prepare and outcome succeed; snapshot fails
				}
				gateway.store.Redis = &poolGuardFailingRedis{UniversalClient: writer, failAt: failAt, persistent: scenario == "record_and_gap_failure"}
				record(gateway)
				// Leave the broken gateway idle. A different instance must see
				// the fence without relying on a later response/flush there.
			case "gap_overflow":
				blocked := &poolGuardBlockedRedis{UniversalClient: writer, entered: make(chan struct{}), release: make(chan struct{})}
				release := sync.OnceFunc(func() { close(blocked.release) })
				gateway.store.Redis = blocked
				fill()
				finished := make(chan struct{})
				t.Cleanup(func() {
					release()
					select {
					case <-finished:
					case <-time.After(5 * time.Second):
						t.Error("gap publisher cleanup did not finish")
					}
				})
				go func() {
					gateway.begin(ctx, id)
					close(finished)
				}()
				select {
				case <-blocked.entered:
				case <-time.After(5 * time.Second):
					t.Fatal("gap publisher did not start")
				}
				// Exercise the actual saturated begin path while its one gap
				// publisher is occupied, including the 4097th distinct account.
				for i := int64(1); i <= 4097; i++ {
					require.Nil(t, gateway.begin(ctx, id+i))
				}
				// Evaluate before releasing the publisher, while the new gaps
				// and overflow are still only in its local queue.
				e, err := main.store.Snapshot(ctx, id+4097, a.version, 5)
				require.NoError(t, err)
				require.False(t, e.Ready)
				main.cursor = id - 1
				main.evaluate(ctx)
				var currentStatus string
				var auditCount int
				require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status FROM accounts WHERE id=$1`, id).Scan(&currentStatus))
				require.Equal(t, service.StatusActive, currentStatus)
				require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM account_auto_config_events WHERE account_id=$1`, id).Scan(&auditCount))
				require.Zero(t, auditCount)
				release()
				select {
				case <-finished:
				case <-time.After(5 * time.Second):
					t.Fatal("gap publisher did not finish")
				}
				drain()
				record(gateway) // also retries a publication whose deadline elapsed
			}
			e, err := main.store.Snapshot(ctx, id, a.version, 5)
			require.NoError(t, err)
			require.False(t, e.Ready)
			wantTotal := int64(2)
			if scenario == "snapshot_failure" || scenario == "gap_overflow" {
				wantTotal = 3
			}
			require.Equal(t, wantTotal, e.Total, "missing events must not be counted as complete outcomes")
			main.cursor = id - 1
			main.evaluate(ctx)
			var status string
			var schedulable bool
			var events int
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status,schedulable FROM accounts WHERE id=$1`, id).Scan(&status, &schedulable))
			require.Equal(t, service.StatusActive, status)
			require.True(t, schedulable)
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM account_auto_config_events WHERE account_id=$1`, id).Scan(&events))
			require.Zero(t, events, "incomplete evidence must not produce a pause/audit")
			if scenario == "gap_overflow" {
				e, err = main.store.Snapshot(ctx, id+10000, a.version, 5)
				require.NoError(t, err)
				require.False(t, e.Ready, "local overflow must publish a shared conservative fence")
			}
			// Fencing is temporary. Once the affected window ages out, fresh
			// gateway evidence can pause through the ordinary evaluator/outbox.
			gateway.store.Redis = writer
			srv.SetTime(now.Add(6 * time.Minute))
			record(gateway) // publishes any retained gap after an isolated outage
			srv.SetTime(now.Add(12 * time.Minute))
			record(gateway)
			record(gateway)
			main.cursor = id - 1
			main.evaluate(ctx)
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status,schedulable FROM accounts WHERE id=$1`, id).Scan(&status, &schedulable))
			require.Equal(t, service.StatusError, status)
			require.True(t, schedulable, "the manual scheduler switch is preserved")
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM account_auto_config_events WHERE account_id=$1 AND kind='pool_error_rate_paused'`, id).Scan(&events))
			require.Equal(t, 1, events)
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM scheduler_outbox WHERE account_id=$1`, id).Scan(&events))
			require.Equal(t, 1, events)
		})
	}
}
