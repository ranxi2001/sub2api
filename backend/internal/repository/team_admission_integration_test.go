//go:build integration

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func admissionDebit(ctx context.Context, tx *sql.Tx, team, user, key int64, amount float64) error {
	return applyTeamBilling(ctx, tx, &service.UsageBillingCommand{TeamID: &team, UserID: user, APIKeyID: key, BalanceCost: amount}, &service.UsageBillingApplyResult{})
}

func TestTeamAdmissionStorm(t *testing.T) {
	for _, mode := range []string{"normal", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			db, team, user, key := teamBillingFixture(t)
			r := &teamRepository{db: db}
			db.SetMaxOpenConns(48)
			db.SetMaxIdleConns(48)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			if mode == "blocked" {
				// Model a database with a finite default lock wait and a slow billing commit.
				var name string
				require.NoError(t, db.QueryRow("SELECT current_database()").Scan(&name))
				_, err := db.Exec("ALTER DATABASE " + pq.QuoteIdentifier(name) + " SET lock_timeout='1500ms'")
				require.NoError(t, err)
				db.SetMaxIdleConns(0)
				db.SetMaxIdleConns(48)
				tx, err := db.BeginTx(ctx, nil)
				require.NoError(t, err)
				defer tx.Rollback()
				require.NoError(t, admissionDebit(ctx, tx, team, user, key, .001))
				deferCommit := make(chan error, 1)
				go func() { time.Sleep(1800 * time.Millisecond); deferCommit <- tx.Commit() }()
				defer func() { require.NoError(t, <-deferCommit) }()
			}
			type sample struct {
				op      string
				elapsed time.Duration
				err     error
			}
			results := make(chan sample, 1200)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range 576 {
				wg.Go(func() {
					<-start
					now := time.Now()
					if i >= 512 {
						tx, err := db.BeginTx(ctx, nil)
						if err == nil {
							defer tx.Rollback()
							// Keep background billing independent of the admission timeout fixture.
							if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout=0"); err == nil {
								err = admissionDebit(ctx, tx, team, user, key, .001)
							}
							if err == nil {
								err = tx.Commit()
							}
						}
						results <- sample{"billing", time.Since(now), err}
						return
					}
					id := fmt.Sprint(i)
					err := r.BeginRequest(ctx, team, user, key, id)
					results <- sample{"begin", time.Since(now), err}
					if err == nil && i%8 == 0 {
						before := time.Now()
						err = r.ReserveRequest(ctx, id, .001)
						results <- sample{"reserve", time.Since(before), err}
					}
					results <- sample{"total", time.Since(now), err}
				})
			}
			close(start)
			wg.Wait()
			close(results)
			latency := map[string][]time.Duration{}
			failures := map[string]map[string]int{}
			for s := range results {
				latency[s.op] = append(latency[s.op], s.elapsed)
				if s.err != nil {
					var pg *pq.Error
					code := "other"
					switch {
					case errors.As(s.err, &pg):
						code = pg.SQLState()
					case errors.Is(s.err, context.Canceled), errors.Is(s.err, context.DeadlineExceeded):
						code = "context"
					}
					if failures[s.op] == nil {
						failures[s.op] = map[string]int{}
					}
					failures[s.op][code]++
				}
			}
			for op, d := range latency {
				slices.Sort(d)
				p := func(n int) time.Duration { return d[(len(d)*n-1)/100] }
				t.Logf("%s n=%d errors=%v p50/p95/p99=%v/%v/%v", op, len(d), failures[op], p(50), p(95), p(99))
			}
			require.Empty(t, failures["billing"])
			require.Empty(t, failures["begin"])
			require.Empty(t, failures["reserve"])
		})
	}
}

func TestTeamAdmissionCommittedPolicy(t *testing.T) {
	db, team, user, key := teamBillingFixture(t)
	r := &teamRepository{db: db}
	ctx := t.Context()
	for _, tc := range []struct {
		change, reset string
		want          error
	}{
		{"teams SET balance=0", "teams SET balance=20", service.ErrTeamInsufficientBalance},
		{"teams SET balance=-1", "teams SET balance=20", service.ErrTeamInsufficientBalance},
		{"team_members SET quota_used=10,quota_month_start=team_current_month()", "team_members SET quota_used=0", service.ErrAPIKeyQuotaExhausted},
		{"teams SET daily_usage_usd=10,daily_window_start=now()", "teams SET daily_usage_usd=0", service.ErrAPIKeyQuotaExhausted},
		{"teams SET monthly_limit_usd=1,monthly_usage_usd=1,monthly_window_start=now()", "teams SET monthly_usage_usd=0", service.ErrAPIKeyQuotaExhausted},
		{"teams SET status='disabled'", "teams SET status='active'", service.ErrTeamForbidden},
		{"team_members SET status='suspended'", "team_members SET status='active'", service.ErrTeamForbidden},
		{"api_keys SET status='disabled'", "api_keys SET status='active'", service.ErrTeamForbidden},
	} {
		_, err := db.Exec("UPDATE " + tc.change)
		require.NoError(t, err)
		require.ErrorIs(t, r.BeginRequest(ctx, team, user, key, "denied"), tc.want, tc.change)
		_, err = db.Exec("UPDATE " + tc.reset)
		require.NoError(t, err)
	}
	require.NoError(t, r.BeginRequest(ctx, team, user, key, "last"))
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, admissionDebit(ctx, tx, team, user, key, 20))
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, r.BeginRequest(ctx, team, user, key, "late"), service.ErrTeamInsufficientBalance)
}

func TestTeamAdmissionDissolution(t *testing.T) {
	db, team, user, key := teamBillingFixture(t)
	r := &teamRepository{db: db}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	require.NoError(t, r.BeginRequest(ctx, team, user, key, "first"))
	_, err := r.DissolveTeamAtomic(ctx, team, user, "busy", nil)
	require.ErrorIs(t, err, service.ErrTeamInflightRequestsActive)
	require.NoError(t, r.EndRequest(ctx, "first"))
	_, err = db.Exec("UPDATE teams SET balance=0 WHERE id=$1", team)
	require.NoError(t, err)
	_, err = r.DepositToTeamAtomic(ctx, team, user, decimal.NewFromInt(20), uuid.NewString(), "test")
	require.NoError(t, err)
	result := make(chan error, 1)
	_, err = r.DissolveTeamAtomic(ctx, team, user, "refund", func(ctx context.Context, tx *sql.Tx) error {
		go func() { result <- r.BeginRequest(ctx, team, user, key, "late") }()
		// Wait for an actual blocked SELECT before allowing the refund to commit.
		for {
			var blocked bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE pg_backend_pid()=ANY(pg_blocking_pids(pid)) AND query LIKE 'SELECT t.balance,%')`).Scan(&blocked); err != nil {
				return err
			}
			if blocked {
				return nil
			}
			time.Sleep(10 * time.Millisecond)
			if _, err := tx.ExecContext(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
				return err
			}
		}
	})
	require.NoError(t, err)
	require.ErrorIs(t, <-result, service.ErrTeamForbidden)
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM team_request_leases WHERE team_id=$1", team).Scan(&count))
	require.Zero(t, count)
}
