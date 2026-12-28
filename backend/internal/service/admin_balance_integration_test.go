//go:build integration

package service_test

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type countingBalanceRepo struct {
	service.UserRepository
	service.AdminBalanceRepository
	attempts int
	loseAck  bool
}

func (r *countingBalanceRepo) LockAdminBalance(ctx context.Context, id int64) error {
	r.attempts++
	if r.loseAck {
		dbent.TxFromContext(ctx).OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(ctx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(ctx, tx); err != nil {
					return err
				}
				return io.ErrUnexpectedEOF
			})
		})
	}
	return r.AdminBalanceRepository.LockAdminBalance(ctx, id)
}

type failingBalanceAudit struct {
	service.RedeemCodeRepository
}

func (r failingBalanceAudit) Create(ctx context.Context, record *service.RedeemCode) error {
	if err := r.RedeemCodeRepository.Create(ctx, record); err != nil {
		return err
	}
	return io.ErrClosedPipe
}

func testAdminBalanceContention(t *testing.T, f lotteryFixture) {
	ctx := context.Background()
	users := &countingBalanceRepo{UserRepository: f.users, AdminBalanceRepository: f.users.(service.AdminBalanceRepository)}
	newAdmin := func(audit service.RedeemCodeRepository) service.AdminService {
		return service.ProvideAdminService(nil, users, nil, nil, nil, nil, audit, nil, nil, nil, nil, nil, nil, f.c, nil, f.subs, repository.NewUserSubscriptionRepository(f.c), nil, nil, nil, nil, nil, nil, f.s, nil, nil)
	}
	codes := repository.NewRedeemCodeRepository(f.c)
	admin := newAdmin(codes)
	_, err := users.AdjustBalance(ctx, f.uid, 100)
	require.NoError(t, err)
	t.Run("audit failure rolls back both counters and record", func(t *testing.T) {
		_, err := newAdmin(failingBalanceAudit{codes}).UpdateUserBalance(ctx, f.uid, 10, "add", "rollback")
		require.ErrorIs(t, err, io.ErrClosedPipe)
		u, err := f.c.User.Get(ctx, f.uid)
		require.NoError(t, err)
		require.EqualValues(t, 100, u.Balance)
		require.Zero(t, u.TotalRecharged)
		var count int
		require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM redeem_codes WHERE used_by=$1`, f.uid).Scan(&count))
		require.Zero(t, count)
	})
	t.Run("lost commit acknowledgement without HTTP key", func(t *testing.T) {
		users.loseAck = true
		defer func() { users.loseAck = false }()
		_, err := admin.UpdateUserBalance(ctx, f.uid, 1, "subtract", "lost ack")
		require.NoError(t, err)
		u, err := f.c.User.Get(ctx, f.uid)
		require.NoError(t, err)
		require.EqualValues(t, 99, u.Balance)
		_, err = users.AdjustBalance(ctx, f.uid, 1)
		require.NoError(t, err)
	})
	var writes atomic.Int64
	var wg sync.WaitGroup
	stop := make(chan struct{})
	defer func() { close(stop); wg.Wait() }()
	const update = `UPDATE users SET updated_at=clock_timestamp() WHERE id=$1`
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				tx, e := f.db.BeginTx(ctx, nil)
				if e != nil {
					t.Error(e)
					return
				}
				if _, e = tx.ExecContext(ctx, update, f.uid); e != nil {
					_ = tx.Rollback()
					t.Error(e)
					return
				}
				time.Sleep(2 * time.Millisecond)
				if e = tx.Commit(); e != nil {
					t.Error(e)
					return
				}
				writes.Add(1)
			}
		}()
	}
	require.Eventually(t, func() bool { return writes.Load() >= 6 }, time.Second, 5*time.Millisecond)
	for _, tc := range []struct {
		op          string
		delta, want float64
	}{{"add", 10, 110}, {"subtract", -10, 100}} {
		t.Run(tc.op, func(t *testing.T) {
			blocker, e := f.db.BeginTx(ctx, nil)
			require.NoError(t, e)
			defer blocker.Rollback()
			_, e = blocker.ExecContext(ctx, update, f.uid)
			require.NoError(t, e)
			timer := time.AfterFunc(1800*time.Millisecond, func() { _ = blocker.Rollback() })
			defer timer.Stop()
			op := service.WithAdminBalanceOperation(ctx, "test", fmt.Sprintf("hot-%d-%s", f.uid, tc.op))
			before, tries := writes.Load(), users.attempts
			start := time.Now()
			_, e = admin.UpdateUserBalance(op, f.uid, 10, tc.op, tc.op)
			elapsed := time.Since(start)
			require.NoError(t, e)
			t.Logf("elapsed=%s attempts=%d concurrent commits=%d", elapsed, users.attempts-tries, writes.Load()-before)
			require.Less(t, elapsed, 30*time.Second)
			require.Greater(t, users.attempts-tries, 1)
			require.Greater(t, writes.Load(), before)
			_, e = admin.UpdateUserBalance(op, f.uid, 10, tc.op, tc.op)
			require.NoError(t, e)
			u, e := f.c.User.Get(ctx, f.uid)
			require.NoError(t, e)
			require.Equal(t, tc.want, u.Balance)
			require.EqualValues(t, 10, u.TotalRecharged)
			var count int
			var value sql.NullFloat64
			e = f.db.QueryRow(`SELECT count(*),sum(value) FROM redeem_codes WHERE used_by=$1 AND type=$2 AND notes=$3 AND status='used'`, f.uid, service.AdjustmentTypeAdminBalance, tc.op).Scan(&count, &value)
			require.NoError(t, e)
			require.Equal(t, 1, count)
			require.Equal(t, tc.delta, value.Float64)
		})
	}
}
