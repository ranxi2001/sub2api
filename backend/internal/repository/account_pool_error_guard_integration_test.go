//go:build integration

package repository

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/poolguard"
	"github.com/Wei-Shaw/sub2api/internal/requestcapture"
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
				done := gateway.begin(ctx, id)
				require.NotNil(t, done)
				done(poolguard.Outcome{Known: true, Failed: true})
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
				done := gateway.begin(ctx, id)
				require.NotNil(t, done)
				done(poolguard.Outcome{Known: true, Failed: true})
				require.NoError(t, mock.ExpectationsWereMet())
				gateway.db = integrationDB
			case "prepare_failure", "record_and_gap_failure", "snapshot_failure":
				failAt := 2 // admission succeeds; prepare fails
				if scenario == "record_and_gap_failure" {
					failAt = 3 // admission and prepare succeed; all later writes fail
				} else if scenario == "snapshot_failure" {
					failAt = 5 // admission, prepare, outcome and settlement succeed; snapshot fails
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
					if done := gateway.begin(ctx, id); done != nil {
						done(poolguard.Outcome{Known: true, Failed: true})
					}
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
					done := gateway.begin(ctx, id+i)
					require.NotNil(t, done)
					done(poolguard.Outcome{})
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

type poolGuardAdvanceAfterCountsRedis struct {
	redis.UniversalClient
	afterCounts func()
}

func (r *poolGuardAdvanceAfterCountsRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	result := r.UniversalClient.Eval(ctx, script, keys, args...)
	if len(keys) == 4 && strings.HasSuffix(keys[1], ":failed") && len(args) == 1 && result.Err() == nil {
		r.afterCounts()
	}
	return result
}

func TestPoolGuardSnapshotTimeAdvanceCannotPauseIncompleteWindow(t *testing.T) {
	ctx := context.Background()
	var id int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO accounts(name,platform,type,status,schedulable,credentials,extra) VALUES('pool-snapshot-time-fixture','openai','apikey','active',true,'{"pool_mode":true,"pool_error_guard":{"enabled":true,"threshold_percent":100,"window_minutes":5,"min_samples":2}}','{}') RETURNING id`).Scan(&id))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM scheduler_outbox WHERE account_id=$1`, id)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM account_auto_config_events WHERE account_id=$1`, id)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, id)
	})
	srv := miniredis.RunT(t)
	atGap := time.Now().Truncate(time.Millisecond)
	srv.SetTime(atGap)
	writer := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	reader := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = writer.Close() })
	t.Cleanup(func() { _ = reader.Close() })
	gateway := newAccountPoolErrorGuard(integrationDB, writer, t.Name(), nil)
	gateway.collectOnly = true
	main := newAccountPoolErrorGuard(integrationDB, reader, t.Name(), nil)
	for range 2 {
		done := gateway.begin(ctx, id)
		require.NotNil(t, done)
		done(poolguard.Outcome{Known: true, Failed: true})
	}
	a, err := main.load(ctx, id)
	require.NoError(t, err)
	require.NoError(t, gateway.store.MarkGaps(ctx, []poolguard.Gap{{Account: id, Version: a.version}}, false))
	atCounts := atGap.Add(5*time.Minute - time.Millisecond)
	snapshots := 0
	main.store.Redis = &poolGuardAdvanceAfterCountsRedis{UniversalClient: reader, afterCounts: func() {
		snapshots++
		srv.SetTime(atGap.Add(5*time.Minute + time.Millisecond))
	}}
	srv.SetTime(atCounts)
	e, err := main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.Equal(t, int64(2), e.Total)
	require.Equal(t, int64(2), e.Failures)
	require.Equal(t, atCounts.UnixMilli(), e.EndMS)
	require.False(t, e.Ready)
	srv.SetTime(atCounts)
	main.cursor = id - 1
	main.evaluate(ctx)
	require.Equal(t, 2, snapshots, "both Snapshot and evaluate must advance time between the actual Lua calls")
	var status string
	var events int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status FROM accounts WHERE id=$1`, id).Scan(&status))
	require.Equal(t, service.StatusActive, status)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM account_auto_config_events WHERE account_id=$1`, id).Scan(&events))
	require.Zero(t, events)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM scheduler_outbox WHERE account_id=$1`, id).Scan(&events))
	require.Zero(t, events)
}

type poolGuardRoundTripFunc func(*http.Request) (*http.Response, error)

func (f poolGuardRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func poolGuardTransportFixture(t *testing.T) (int64, *miniredis.Miniredis, *accountPoolErrorGuard, *accountPoolErrorGuard) {
	t.Helper()
	ctx := context.Background()
	var id int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO accounts(name,platform,type,status,schedulable,credentials,extra) VALUES('pool-admission-fixture','openai','apikey','active',true,'{"pool_mode":true,"pool_error_guard":{"enabled":true,"threshold_percent":100,"window_minutes":5,"min_samples":2}}','{}') RETURNING id`).Scan(&id))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM scheduler_outbox WHERE account_id=$1`, id)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM account_auto_config_events WHERE account_id=$1`, id)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, id)
	})
	srv := miniredis.RunT(t)
	srv.SetTime(time.Now())
	writer := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	reader := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = writer.Close() })
	t.Cleanup(func() { _ = reader.Close() })
	gateway := newAccountPoolErrorGuard(integrationDB, writer, t.Name(), nil)
	gateway.collectOnly = true
	main := newAccountPoolErrorGuard(integrationDB, reader, t.Name(), nil)
	return id, srv, gateway, main
}

func poolGuardTransportRequest(t *testing.T, caller context.Context, g *accountPoolErrorGuard, id int64) *http.Request {
	t.Helper()
	ctx := requestcapture.WithAccount(caller, id)
	ctx = context.WithValue(ctx, poolGuardContextKey{}, poolGuardRequest{guard: g, caller: caller})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://upstream.invalid/v1/responses", strings.NewReader(`{"input":"synthetic"}`))
	require.NoError(t, err)
	return req
}

func assertPoolGuardActiveWithoutEvents(t *testing.T, id int64) {
	t.Helper()
	ctx := context.Background()
	var status string
	var events int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status FROM accounts WHERE id=$1`, id).Scan(&status))
	require.Equal(t, service.StatusActive, status)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM account_auto_config_events WHERE account_id=$1`, id).Scan(&events))
	require.Zero(t, events)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM scheduler_outbox WHERE account_id=$1`, id).Scan(&events))
	require.Zero(t, events)
}

func TestPoolGuardTransportAdmissionOutcomeLifecycle(t *testing.T) {
	for _, scenario := range []string{"complete", "request_rejection", "canceled", "no_body", "compressed", "network_error", "begin_full", "completion_full", "load_failure"} {
		t.Run(scenario, func(t *testing.T) {
			id, srv, gateway, main := poolGuardTransportFixture(t)
			ctx := context.Background()
			a, err := main.load(ctx, id)
			require.NoError(t, err)
			caller, cancel := context.WithCancel(ctx)
			defer cancel()
			req := poolGuardTransportRequest(t, caller, gateway, id)
			fill := func() {
				for i := 0; i < cap(gateway.slots); i++ {
					gateway.slots <- struct{}{}
				}
			}
			if scenario == "begin_full" {
				fill()
			}
			if scenario == "load_failure" {
				db, mock, err := sqlmock.New()
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Close() })
				mock.ExpectQuery("SELECT COALESCE").WithArgs(id).WillReturnError(errors.New("fixture load failure"))
				gateway.db = db
				t.Cleanup(func() { require.NoError(t, mock.ExpectationsWereMet()) })
			}
			payload := `{"status":"completed"}`
			calls := 0
			upstreamErr := errors.New("synthetic upstream connection failure")
			transport := &accountResponseTransport{base: poolGuardRoundTripFunc(func(actual *http.Request) (*http.Response, error) {
				calls++
				require.Same(t, req, actual)
				e, err := main.store.Snapshot(ctx, id, a.version, 5)
				require.NoError(t, err)
				require.False(t, e.Ready, "admission must be visible before the actual upstream send")
				require.Zero(t, e.Total)
				if scenario == "completion_full" {
					fill()
				}
				if scenario == "canceled" {
					cancel()
					return nil, context.Canceled
				}
				if scenario == "network_error" {
					return nil, upstreamErr
				}
				response := &http.Response{StatusCode: 200, Header: make(http.Header)}
				if scenario == "request_rejection" {
					response.StatusCode = 400
					payload = `{"error":{"type":"invalid_request_error","code":"unsupported_parameter"}}`
				}
				if scenario == "compressed" {
					response.Header.Set("Content-Encoding", "gzip")
				}
				if scenario != "no_body" {
					response.Body = io.NopCloser(strings.NewReader(payload))
				}
				return response, nil
			})}
			resp, sendErr := transport.RoundTrip(req)
			if scenario == "canceled" {
				require.ErrorIs(t, sendErr, context.Canceled)
			} else if scenario == "network_error" {
				require.ErrorIs(t, sendErr, upstreamErr)
			} else {
				require.NoError(t, sendErr)
				if resp.Body != nil {
					forwarded, err := io.ReadAll(resp.Body)
					require.NoError(t, err)
					require.Equal(t, payload, string(forwarded))
					require.NoError(t, resp.Body.Close())
					require.NoError(t, resp.Body.Close()) // EOF/Close must not double count
				}
			}
			require.Equal(t, 1, calls, "sampling must neither reject nor replay the model request")
			for len(gateway.slots) > 0 {
				<-gateway.slots
			}
			e, err := main.store.Snapshot(ctx, id, a.version, 5)
			require.NoError(t, err)
			switch scenario {
			case "complete", "network_error":
				require.True(t, e.Ready)
				require.Equal(t, int64(1), e.Total)
				if scenario == "network_error" {
					require.Equal(t, int64(1), e.Failures)
				} else {
					require.Zero(t, e.Failures)
				}
			case "begin_full", "completion_full", "load_failure":
				require.False(t, e.Ready)
				require.Zero(t, e.Total)
				srv.SetTime(time.Now().Add(6 * time.Minute))
				e, err = main.store.Snapshot(ctx, id, a.version, 5)
				require.NoError(t, err)
				require.True(t, e.Ready, "dropped observations age out after their window, not the lease")
			default:
				require.True(t, e.Ready, "exclusions and cancellation release their acknowledged intent")
				require.Zero(t, e.Total)
			}
			assertPoolGuardActiveWithoutEvents(t, id)
		})
	}
}

func TestPoolGuardTransportAdmissionFencesEvaluatorBeforePublicationACK(t *testing.T) {
	id, srv, gateway, main := poolGuardTransportFixture(t)
	ctx := context.Background()
	a, err := main.load(ctx, id)
	require.NoError(t, err)
	// Populate an already breached window through the production transport.
	sends := 0
	seed := &accountResponseTransport{base: poolGuardRoundTripFunc(func(*http.Request) (*http.Response, error) {
		sends++
		return &http.Response{StatusCode: 503, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":{}}`))}, nil
	})}
	for range 2 {
		resp, err := seed.RoundTrip(poolGuardTransportRequest(t, ctx, gateway, id))
		require.NoError(t, err)
		_, err = io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
	e, err := main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.True(t, a.policy.Breached(e))
	blocked := &poolGuardPrePublicationRedis{UniversalClient: gateway.store.Redis, entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(blocked.release) })
	gateway.store.Redis = blocked
	for i := 0; i < cap(gateway.slots); i++ {
		gateway.slots <- struct{}{}
	}
	finished := make(chan struct{})
	var workerErr error
	t.Cleanup(func() {
		if err := joinPoolGuardPublisher(release, finished); err != nil {
			t.Error(err)
		}
	})
	// Cancellation of the request never substitutes for cleanup's fresh join.
	caller, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer close(finished)
		resp, err := seed.RoundTrip(poolGuardTransportRequest(t, caller, gateway, id))
		if err != nil {
			workerErr = err
			return
		}
		_, workerErr = io.ReadAll(resp.Body)
		if err := resp.Body.Close(); workerErr == nil {
			workerErr = err
		}
	}()
	select {
	case <-blocked.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("transport's gap publisher did not block")
	}
	e, err = main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.Equal(t, int64(2), e.Total)
	require.Equal(t, int64(2), e.Failures)
	require.False(t, e.Ready, "the intent was acknowledged before the saturated collector reached gap publication")
	for _, key := range srv.Keys() {
		require.False(t, strings.HasSuffix(key, ":gaps:publishing"), "the publisher has not registered its shared fence")
	}
	main.cursor = id - 1
	main.evaluate(ctx)
	assertPoolGuardActiveWithoutEvents(t, id)
	require.NoError(t, joinPoolGuardPublisher(release, finished))
	require.NoError(t, workerErr)
	require.Equal(t, 3, sends, "the dropped collector still sends exactly once")
	for len(gateway.slots) > 0 {
		<-gateway.slots
	}
	flushCtx, cancelFlush := context.WithTimeout(ctx, 5*time.Second)
	defer cancelFlush()
	require.True(t, gateway.flushGaps(flushCtx))
	e, err = main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.False(t, e.Ready)
	require.Equal(t, int64(2), e.Total, "the uncollected response never enters the denominator")
	// After the incomplete window expires, ordinary transport samples can pause.
	srv.SetTime(time.Now().Add(6 * time.Minute))
	for range 2 {
		resp, err := seed.RoundTrip(poolGuardTransportRequest(t, ctx, gateway, id))
		require.NoError(t, err)
		_, err = io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
	main.cursor = id - 1
	main.evaluate(ctx)
	var status string
	var events int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status FROM accounts WHERE id=$1`, id).Scan(&status))
	require.Equal(t, service.StatusError, status)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM account_auto_config_events WHERE account_id=$1`, id).Scan(&events))
	require.Equal(t, 1, events)
}

type poolGuardAdmissionFailureRedis struct {
	redis.UniversalClient
	all, settlement, record bool
}

func (r *poolGuardAdmissionFailureRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	isSettlement := len(keys) > 0 && strings.Contains(keys[0], ":admission}") && len(args) == 2
	if r.all || (r.settlement && isSettlement) || (r.record && len(keys) == 4 && len(args) == 4) {
		return redis.NewCmdResult(nil, errors.New("synthetic collector Redis failure"))
	}
	return r.UniversalClient.Eval(ctx, script, keys, args...)
}

func TestPoolGuardTransportAdmissionFailureAndSettlementRecovery(t *testing.T) {
	for _, scenario := range []string{"before_acknowledgement", "settlement", "record_and_settlement"} {
		t.Run(scenario, func(t *testing.T) {
			id, srv, gateway, main := poolGuardTransportFixture(t)
			ctx := context.Background()
			a, err := main.load(ctx, id)
			require.NoError(t, err)
			failing := &poolGuardAdmissionFailureRedis{UniversalClient: gateway.store.Redis,
				all: scenario == "before_acknowledgement", settlement: scenario != "before_acknowledgement", record: scenario == "record_and_settlement"}
			gateway.store.Redis = failing
			calls := 0
			transport := &accountResponseTransport{base: poolGuardRoundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"status":"completed"}`))}, nil
			})}
			resp, err := transport.RoundTrip(poolGuardTransportRequest(t, ctx, gateway, id))
			require.NoError(t, err)
			forwarded, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, `{"status":"completed"}`, string(forwarded))
			require.NoError(t, resp.Body.Close())
			require.Equal(t, 1, calls)
			e, err := main.store.Snapshot(ctx, id, a.version, 5)
			require.NoError(t, err)
			if scenario == "before_acknowledgement" {
				// No Redis operation from this collector was acknowledged. The
				// healthy remote cannot discover a preregistration partition.
				require.True(t, e.Ready)
				require.Zero(t, e.Total)
			} else {
				require.False(t, e.Ready, "a failed release must retain its acknowledged fence")
				main.cursor = id - 1
				main.evaluate(ctx)
			}
			assertPoolGuardActiveWithoutEvents(t, id)
			failing.all, failing.settlement, failing.record = false, false, false
			flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			require.True(t, gateway.flushGaps(flushCtx))
			srv.SetTime(time.Now().Add(6 * time.Minute))
			e, err = main.store.Snapshot(ctx, id, a.version, 5)
			require.NoError(t, err)
			require.True(t, e.Ready, "retrying the release must recover without waiting out a whole admission lease")
			require.Zero(t, e.Total)
		})
	}
}

// Stop before forwarding BeginGapPublication to Redis. Only the request's
// acknowledged admission can protect the evaluator at this point.
type poolGuardPrePublicationRedis struct {
	redis.UniversalClient
	once             sync.Once
	entered, release chan struct{}
}

func (r *poolGuardPrePublicationRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	if len(keys) > 0 && strings.HasSuffix(keys[0], ":gaps:publishing") {
		r.once.Do(func() {
			close(r.entered)
			<-r.release
		})
	}
	return r.UniversalClient.Eval(ctx, script, keys, args...)
}

func joinPoolGuardPublisher(release func(), finished <-chan struct{}) error {
	release()
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	select {
	case <-finished:
		return nil
	case <-cleanupCtx.Done():
		return errors.New("gap publisher did not join during cleanup")
	}
}

func TestPoolGuardAdmissionProtectsLoadAndCompletionRejectionBeforePublicationACK(t *testing.T) {
	for _, scenario := range []string{"load_failure", "completion_queue_full"} {
		t.Run(scenario, func(t *testing.T) {
			id, _, gateway, main := poolGuardTransportFixture(t)
			ctx := context.Background()
			for range 2 {
				done := gateway.begin(ctx, id)
				require.NotNil(t, done)
				done(poolguard.Outcome{Known: true, Failed: true})
			}
			a, err := main.load(ctx, id)
			require.NoError(t, err)
			var completion func(poolguard.Outcome)
			if scenario == "load_failure" {
				db, mock, err := sqlmock.New()
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Close() })
				mock.ExpectQuery("SELECT COALESCE").WithArgs(id).WillReturnError(errors.New("synthetic load failure"))
				gateway.db = db
				gateway.cache = map[int64]poolGuardAccount{}
				t.Cleanup(func() { require.NoError(t, mock.ExpectationsWereMet()) })
			} else {
				completion = gateway.begin(ctx, id)
				require.NotNil(t, completion)
				for i := 0; i < cap(gateway.slots); i++ {
					gateway.slots <- struct{}{}
				}
			}
			blocked := &poolGuardPrePublicationRedis{UniversalClient: gateway.store.Redis, entered: make(chan struct{}), release: make(chan struct{})}
			release := sync.OnceFunc(func() { close(blocked.release) })
			gateway.store.Redis = blocked
			finished := make(chan struct{})
			t.Cleanup(func() {
				if err := joinPoolGuardPublisher(release, finished); err != nil {
					t.Error(err)
				}
			})
			go func() {
				defer close(finished)
				if scenario == "load_failure" {
					completion = gateway.begin(ctx, id)
				}
				if completion != nil {
					completion(poolguard.Outcome{Known: true, Failed: false})
				}
			}()
			select {
			case <-blocked.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("publisher did not stop before its shared ACK")
			}
			e, err := main.store.Snapshot(ctx, id, a.version, 5)
			require.NoError(t, err)
			require.Equal(t, int64(2), e.Total)
			require.False(t, e.Ready)
			main.cursor = id - 1
			main.evaluate(ctx)
			assertPoolGuardActiveWithoutEvents(t, id)
			require.NoError(t, joinPoolGuardPublisher(release, finished))
		})
	}
}

func TestPoolGuardOverlappingAdmissionsKeepOtherAttemptFenced(t *testing.T) {
	id, _, gateway, main := poolGuardTransportFixture(t)
	ctx := context.Background()
	a, err := main.load(ctx, id)
	require.NoError(t, err)
	first := gateway.begin(ctx, id)
	second := main.begin(ctx, id)
	require.NotNil(t, first)
	require.NotNil(t, second)
	t.Cleanup(func() { first(poolguard.Outcome{}); second(poolguard.Outcome{}) })
	first(poolguard.Outcome{Known: true, Failed: true})
	// A duplicate callback must not settle a different publisher's admission.
	first(poolguard.Outcome{})
	e, err := main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.Equal(t, int64(1), e.Total)
	require.False(t, e.Ready)
	second(poolguard.Outcome{})
	e, err = main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	require.Equal(t, int64(1), e.Total)
	assertPoolGuardActiveWithoutEvents(t, id)
}

// The second request pauses immediately after its admission ACK, before either
// collector rejection or gap publication. A separate live guard evaluates the
// pre-existing breached window while no publication fence exists.
type poolGuardAfterAdmissionRedis struct {
	redis.UniversalClient
	once             sync.Once
	entered, release chan struct{}
}

func (r *poolGuardAfterAdmissionRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	result := r.UniversalClient.Eval(ctx, script, keys, args...)
	if len(keys) == 3 && strings.Contains(keys[0], ":admission}") && len(args) == 1 && result.Err() == nil {
		r.once.Do(func() {
			close(r.entered)
			<-r.release
		})
	}
	return result
}

func TestPoolGuardAdmissionACKFencesEvaluatorBeforeCollectorRejection(t *testing.T) {
	id, _, gateway, main := poolGuardTransportFixture(t)
	ctx := context.Background()
	for range 2 {
		done := gateway.begin(ctx, id)
		require.NotNil(t, done)
		done(poolguard.Outcome{Known: true, Failed: true})
	}
	a, err := main.load(ctx, id)
	require.NoError(t, err)
	for i := 0; i < cap(gateway.slots); i++ {
		gateway.slots <- struct{}{}
	}
	blocked := &poolGuardAfterAdmissionRedis{UniversalClient: gateway.store.Redis, entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(blocked.release) })
	gateway.store.Redis = blocked
	finished := make(chan struct{})
	t.Cleanup(func() {
		if err := joinPoolGuardPublisher(release, finished); err != nil {
			t.Error(err)
		}
	})
	go func() {
		defer close(finished)
		if done := gateway.begin(ctx, id); done != nil {
			done(poolguard.Outcome{Known: true, Failed: false})
		}
	}()
	select {
	case <-blocked.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("admission did not stop after acknowledgement")
	}
	e, err := main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.Equal(t, int64(2), e.Total)
	require.Equal(t, int64(2), e.Failures)
	require.False(t, e.Ready)
	main.cursor = id - 1
	main.evaluate(ctx)
	assertPoolGuardActiveWithoutEvents(t, id)
	require.NoError(t, joinPoolGuardPublisher(release, finished))
}

func TestPoolGuardCallerCancellationReleasesUnreadBodyAdmission(t *testing.T) {
	id, _, gateway, main := poolGuardTransportFixture(t)
	ctx := context.Background()
	a, err := main.load(ctx, id)
	require.NoError(t, err)
	caller, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	transport := &accountResponseTransport{base: poolGuardRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"status":"completed"}`))}, nil
	})}
	resp, err := transport.RoundTrip(poolGuardTransportRequest(t, caller, gateway, id))
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	e, err := main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.False(t, e.Ready)
	cancel()
	// Do not read or close the body to provoke completion: the caller context
	// must release the intent by itself, even if transport cleanup is delayed.
	require.Eventually(t, func() bool {
		e, err := main.store.Snapshot(ctx, id, a.version, 5)
		return err == nil && e.Ready && e.Total == 0
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, resp.Body.Close())
	e, err = main.store.Snapshot(ctx, id, a.version, 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	require.Zero(t, e.Total)
	assertPoolGuardActiveWithoutEvents(t, id)
}
