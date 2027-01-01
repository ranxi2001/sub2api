//go:build integration

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/regional/ledger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

// A lock wait proves that the first transaction has reached its barrier.
// Poll from an independent connection so pg_stat_activity gets a fresh snapshot.
func awaitQuotaLock(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	require.Eventually(t, func() bool {
		var waiting bool
		err := db.QueryRow(`SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
 AND wait_event_type='Lock' AND query ILIKE '%'||$1||'%')`, query).Scan(&waiting)
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
}

func TestQuotaFundingLockOrder(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprintf("taskFirst=%t", reverse), func(t *testing.T) {
			ctx, r, v, u := videoPrechargeFixture(t)
			db := r.db
			task := &customAPITaskRepository{db: db}
			video := &videoTaskRepository{db: db}
			hold := service.CustomTaskHold{ID: uuid.NewString(), UserID: u.ID, APIKeyID: v.Task.APIKeyID, Amount: 1}
			first := func() error { return video.ReserveVideo(ctx, v, "video") }
			second := func() error { return task.ReserveTaskHold(ctx, &hold) }
			table := "video_tasks"
			if reverse {
				first, second = second, first
				table = "custom_api_task_holds"
			}
			barrier, err := db.Begin()
			require.NoError(t, err)
			defer barrier.Rollback()
			_, err = barrier.Exec("LOCK TABLE " + table + " IN SHARE MODE")
			require.NoError(t, err)
			var g errgroup.Group
			g.Go(first)
			awaitQuotaLock(t, db, "INSERT INTO "+table)
			g.Go(second)
			awaitQuotaLock(t, db, "SELECT id FROM users")
			require.NoError(t, barrier.Commit())
			require.NoError(t, g.Wait())
			require.NoError(t, task.ReserveTaskHold(ctx, &hold))
			require.ErrorIs(t, video.ReserveVideo(ctx, v, "video"), service.ErrVideoDuplicate)
			var balance, frozen float64
			require.NoError(t, db.QueryRow("SELECT balance,frozen_balance FROM users WHERE id=$1", u.ID).Scan(&balance, &frozen))
			require.Equal(t, 7., balance)
			require.Equal(t, 3., frozen)
		})
	}
}

func TestQuotaFundingResetAndReplay(t *testing.T) {
	ctx, r, v, u := videoPrechargeFixture(t)
	key := v.Task.APIKeyID
	task := &customAPITaskRepository{db: r.db}
	hold := service.CustomTaskHold{ID: uuid.NewString(), UserID: u.ID, APIKeyID: key, Amount: 10}
	require.NoError(t, insertTestDelta(r, key, 90, "before"))
	reset, err := r.db.Begin()
	require.NoError(t, err)
	defer reset.Rollback()
	_, err = reset.Exec("UPDATE api_keys SET quota_reset_epoch=quota_reset_epoch+1,quota_used=0,quota=10 WHERE id=$1", key)
	require.NoError(t, err)
	var g errgroup.Group
	for range 8 {
		g.Go(func() error { copy := hold; return task.ReserveTaskHold(ctx, &copy) })
	}
	awaitQuotaLock(t, r.db, "SELECT k.id,k.quota_reset_epoch")
	// A competing FK check must be compatible with the wallet lock.
	_, err = reset.Exec("SELECT id FROM users WHERE id=$1 FOR KEY SHARE NOWAIT", u.ID)
	require.NoError(t, err)
	require.NoError(t, reset.Commit())
	require.NoError(t, g.Wait())
	var ok bool
	require.NoError(t, r.db.QueryRow(`SELECT balance=0 AND frozen_balance=10 AND h.quota_epoch=1 AND d.status='discarded_stale_epoch'
 FROM users u JOIN custom_api_task_holds h ON u.id=h.user_id JOIN api_key_quota_delta_ledger d ON d.api_key_id=h.api_key_id WHERE h.id=$1`, hold.ID).Scan(&ok))
	require.True(t, ok)
	hold.Amount = 1
	require.ErrorIs(t, task.ReserveTaskHold(ctx, &hold), service.ErrUsageBillingRequestConflict)
}

func TestQuotaMixedAdmission(t *testing.T) {
	ctx := context.Background()
	r, c, _, client := durableBillingFixture(t)
	db := r.db
	db.SetMaxOpenConns(16)
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 1})
	key := c.APIKeyID
	run := func(q string, args ...any) { t.Helper(); _, err := db.Exec(q, args...); require.NoError(t, err) }
	run("UPDATE api_keys SET group_id=$1,quota=10,quota_used=2 WHERE id=$2", group.ID, key)
	run("UPDATE accounts SET platform='openai',status='active',schedulable=true WHERE id=$1", c.AccountID)
	run("INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)", c.AccountID, group.ID)
	require.NoError(t, insertTestDelta(r, key, 3, "pending"))
	gateway := &apiKeyRepository{client: client, sql: db}
	require.NoError(t, gateway.ReserveGatewayQuota(ctx, key, 0, "initial", 2, 300))
	task := &customAPITaskRepository{db: db}
	reserve := func(i int) error {
		id := uuid.NewString()
		switch i % 4 {
		case 0:
			return gateway.ReserveGatewayQuota(ctx, key, 0, id, 1, 300)
		case 1:
			return task.ReserveTaskHold(ctx, &service.CustomTaskHold{ID: id, UserID: c.UserID, APIKeyID: key, GroupID: &group.ID, Amount: 1})
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if i%4 == 2 {
			v := &service.VideoPrecharge{Amount: 1}
			v.Event.Command = c
			v.Task.ID = id
			err = checkVideoKey(ctx, tx, v)
		} else {
			err = (RegionalBudgetScope{}).Reserve(ctx, tx, id, c.UserID, key, c.AccountID, 1000000000, time.Now())
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	var accepted atomic.Int32
	var g errgroup.Group
	for i := range 100 {
		g.Go(func() error {
			err := reserve(i)
			if errors.Is(err, service.ErrAPIKeyQuotaExhausted) || errors.Is(err, ledger.ErrExhausted) {
				return nil
			}
			if err == nil {
				accepted.Add(1)
			}
			return err
		})
	}
	require.NoError(t, g.Wait())
	require.Equal(t, int32(3), accepted.Load())
	live := &service.APIKey{ID: key}
	require.NoError(t, gateway.LiveQuota(ctx, live))
	require.Equal(t, 10., live.QuotaUsed)
}

func TestQuotaDeltaRunBoundaries(t *testing.T) {
	r, c, _, _ := durableBillingFixture(t)
	_, err := r.db.Exec(`CREATE TABLE quota_writes(amount numeric);
 CREATE FUNCTION record_quota_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 INSERT INTO quota_writes VALUES(NEW.quota_used); RETURN NEW; END $$;
 CREATE TRIGGER record_quota_write AFTER UPDATE OF quota_used ON api_keys FOR EACH ROW EXECUTE FUNCTION record_quota_write()`)
	require.NoError(t, err)
	for i, d := range []float64{1, 2, -5, 4, 5, 0.000000004, 0.000000004} {
		require.NoError(t, insertTestDelta(r, c.APIKeyID, d, fmt.Sprint(i)))
	}
	for i := range 2 {
		require.NoError(t, insertTestDelta(r, 987654321, 1, fmt.Sprintf("missing%d", i)))
	}
	n, err := r.FlushAPIKeyQuotaDeltas(context.Background(), nil)
	require.NoError(t, err)
	require.Equal(t, 9, n)
	var ok bool
	require.NoError(t, r.db.QueryRow(`SELECT (SELECT count(*)=5 AND sum(amount)=30 FROM quota_writes)
 AND (SELECT quota_used=9 FROM api_keys WHERE id=$1)
 AND count(*)=9 AND bool_and(attempts=1 AND CASE WHEN api_key_id=$1 THEN applied AND applied_at IS NOT NULL AND status='applied'
 ELSE NOT applied AND applied_at IS NULL AND status='orphaned_missing_key' END) FROM api_key_quota_delta_ledger`, c.APIKeyID).Scan(&ok))
	require.True(t, ok)
}

func TestQuotaTeamBatchLocksAllFundsBeforeKeys(t *testing.T) {
	db, team, user, key := teamBillingFixture(t)
	ctx := context.Background()
	var personal int64
	require.NoError(t, db.QueryRow("INSERT INTO api_keys(user_id,key,name) VALUES($1,$2,'personal') RETURNING id", user, uuid.NewString()).Scan(&personal))
	barrier, err := db.Begin()
	require.NoError(t, err)
	defer barrier.Rollback()
	_, err = barrier.Exec("SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE", user)
	require.NoError(t, err)
	repo := &usageBillingRepository{db: db}
	amount := 1.
	cmds := []*service.UsageBillingCommand{
		{UserID: user, APIKeyID: key, TeamID: &team, RequestID: uuid.NewString(), BalanceCost: 1, APIKeyQuotaCost: 1, QuotedActualCost: &amount},
		{UserID: user, APIKeyID: personal, RequestID: uuid.NewString(), BalanceCost: 1, APIKeyQuotaCost: 1},
	}
	var g errgroup.Group
	g.Go(func() error { _, err := repo.ApplyBatch(ctx, cmds); return err })
	awaitQuotaLock(t, db, "SELECT id FROM users")
	_, err = barrier.Exec("SELECT id FROM api_keys WHERE id=$1 FOR NO KEY UPDATE NOWAIT", key)
	require.NoError(t, err)
	require.NoError(t, barrier.Commit())
	require.NoError(t, g.Wait())
	n, err := repo.FlushAPIKeyQuotaDeltas(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	var ok bool
	require.NoError(t, db.QueryRow("SELECT u.balance=99 AND t.balance=19 AND (SELECT sum(quota_used)=2 FROM api_keys) FROM users u JOIN teams t ON t.owner_user_id=u.id WHERE t.id=$1", team).Scan(&ok))
	require.True(t, ok)
}
