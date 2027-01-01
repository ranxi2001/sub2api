//go:build integration

package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

func TestQuotaHardeningReceipts(t *testing.T) {
	ctx := context.Background()
	r, c, _, client := durableBillingFixture(t)
	key := c.APIKeyID
	repo := &apiKeyRepository{client: client, sql: r.db}
	run := func(q string, args ...any) { t.Helper(); _, err := r.db.Exec(q, args...); require.NoError(t, err) }
	number := func(q string) float64 {
		t.Helper()
		var v float64
		require.NoError(t, r.db.QueryRow(q).Scan(&v))
		return v
	}
	flush := func(want float64) {
		t.Helper()
		_, err := r.FlushAPIKeyQuotaDeltas(ctx, nil)
		require.NoError(t, err)
		require.Equal(t, want, number("SELECT quota_used FROM api_keys"))
	}
	reset := func() {
		t.Helper()
		require.NoError(t, repo.Update(ctx, &service.APIKey{ID: key}, service.APIKeyUpdateFields{QuotaUsed: true}))
	}
	transact := func(f func(*sql.Tx) error) error {
		tx, err := r.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = f(tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	hold := func(id string) {
		t.Helper()
		require.NoError(t, transact(func(tx *sql.Tx) error { return enqueueAPIKeyQuotaDelta(ctx, tx, key, 5, id, "video_precharge") }))
	}
	refund := func(id, ref string, n float64) error {
		return transact(func(tx *sql.Tx) error { return refundQuota(ctx, tx, key, n, id, ref) })
	}
	k := &service.APIKey{ID: key}
	require.NoError(t, repo.LiveQuota(ctx, k))
	c.QuotaEpoch = k.QuotaEpoch
	require.NoError(t, insertTestDelta(r, key, 3, "prior"))
	reset()
	_, err := r.Apply(ctx, &c)
	require.NoError(t, err)
	flush(0)
	require.Equal(t, 2., number("SELECT count(*) FROM api_key_quota_delta_ledger WHERE status='discarded_stale_epoch' AND applied"))
	require.Equal(t, 99., number("SELECT balance FROM users WHERE id="+fmt.Sprint(c.UserID)))
	hold("first")
	flush(5)
	reset()
	require.NoError(t, insertTestDelta(r, key, 2, "new"))
	require.NoError(t, refund("first", "old-refund", 5))
	flush(2)
	hold("second")
	require.NoError(t, refund("second", "partial", 2))
	require.NoError(t, refund("second", "partial", 2))
	require.ErrorIs(t, refund("second", "partial", 1), service.ErrUsageBillingRequestConflict)
	require.ErrorIs(t, refund("second", "excess", 4), service.ErrUsageBillingRequestConflict)
	flush(5)
	require.NoError(t, refund("second", "remainder", 3))
	flush(2)
	reset()
	c.RequestID = "manual"
	c.RequestFingerprint = ""
	c.QuotaEpoch = nil
	c.APIKeyQuotaCost = 6
	c.BalanceCost = 0
	_, err = r.Apply(ctx, &c)
	require.NoError(t, err)
	run(`INSERT INTO usage_billing_quotes(request_id,api_key_id,request_fingerprint,quoted_actual_cost,canonical_actual_cost)
 VALUES('manual',$1,'test',6,6) ON CONFLICT DO NOTHING`, key)
	id := int64(number("SELECT id FROM api_key_quota_delta_ledger WHERE source_ref='usage:manual'"))
	for _, want := range []bool{true, false} {
		applied, err := r.ReconcileVerifiableQuotaBackfill(ctx, key, id, nil)
		require.NoError(t, err)
		require.Equal(t, want, applied)
	}
	flush(6)
	run("UPDATE api_keys SET quota_used=9")
	x, err := r.InspectQuotaReconciliation(ctx, key)
	require.NoError(t, err)
	require.True(t, x.Isolate)
	require.Equal(t, 6., x.Verified)
	flush(9)
	reset()
	hold("switch")
	t.Setenv("SUB2API_QUOTA_SETTLEMENT", "sync")
	require.NoError(t, refund("switch", "switch-refund", 5))
	require.Zero(t, number("SELECT count(*) FROM api_key_quota_delta_ledger WHERE status='pending'"))
	require.Zero(t, number("SELECT quota_used FROM api_keys"))
	hold("sync-video")
	require.Equal(t, 5., number("SELECT quota_used FROM api_keys"))
	require.NoError(t, refund("sync-video", "sync-return", 5))
	require.Zero(t, number("SELECT quota_used FROM api_keys"))
	c.RequestID = "sync"
	c.RequestFingerprint = ""
	_, err = r.Apply(ctx, &c)
	require.NoError(t, err)
	t.Setenv("SUB2API_QUOTA_SETTLEMENT", "")
	_, err = r.Apply(ctx, &c)
	require.NoError(t, err)
	flush(6)
	require.Zero(t, number("SELECT count(*) FROM api_key_quota_delta_ledger WHERE source_ref='usage:sync'"))
	require.NoError(t, insertTestDelta(r, 99999, 1, "missing"))
	flush(6)
	flush(6)
	require.Equal(t, 1., number("SELECT count(*) FROM api_key_quota_delta_ledger WHERE NOT applied AND status='orphaned_missing_key' AND attempts=1 AND error_message<>''"))
}

func TestQuotaHardeningConcurrentAdmission(t *testing.T) {
	ctx := context.Background()
	r, c, _, client := durableBillingFixture(t)
	r.db.SetMaxOpenConns(24)
	key := c.APIKeyID
	repo := &apiKeyRepository{client: client, sql: r.db}
	for _, burst := range []int{100, 500, 1000} {
		require.NoError(t, repo.Update(ctx, &service.APIKey{ID: key}, service.APIKeyUpdateFields{QuotaUsed: true}))
		_, err := r.db.Exec("UPDATE api_keys SET quota=10,rate_limit_1d=100")
		require.NoError(t, err)
		_, err = r.db.Exec("INSERT INTO custom_api_task_holds(id,user_id,api_key_id,amount) VALUES($1,$2,$3,3)", fmt.Sprint(burst), c.UserID, key)
		require.NoError(t, err)
		require.NoError(t, insertTestDelta(r, key, 5, fmt.Sprint(burst)))
		var accepted atomic.Int32
		var g errgroup.Group
		for i := range burst {
			g.Go(func() error {
				tx, e := r.db.Begin()
				if e != nil {
					return e
				}
				defer tx.Rollback()
				v := &service.VideoPrecharge{Amount: 1}
				v.Event.Command = c
				v.Task.ID = fmt.Sprintf("%d-%d", burst, i)
				if e = checkVideoKey(ctx, tx, v); e == service.ErrAPIKeyQuotaExhausted {
					return nil
				} else if e != nil {
					return e
				}
				if e = tx.Commit(); e != nil {
					return e
				}
				accepted.Add(1)
				return nil
			})
		}
		require.NoError(t, g.Wait())
		require.Equal(t, int32(2), accepted.Load())
		t.Logf("burst=%d accepted=%d", burst, accepted.Load())
		k := &service.APIKey{ID: key}
		require.NoError(t, repo.LiveQuota(ctx, k))
		require.True(t, k.IsQuotaExhausted())
	}
	var credential string
	require.NoError(t, r.db.QueryRow("SELECT key FROM api_keys WHERE id=$1", key).Scan(&credential))
	addr := apiKeyAuthCacheKey(fmt.Sprintf("%x", sha256.Sum256([]byte(credential))))
	require.NoError(t, integrationRedis.Set(ctx, addr, "old", time.Minute).Err())
	svc := service.NewAPIKeyService(repo, nil, nil, nil, nil, NewAPIKeyCache(integrationRedis), &config.Config{})
	lanes := service.NewUsageBillingLaneCombiner(r)
	defer lanes.Stop()
	pool := service.ProvideUsageRecordWorkerPool(&config.Config{}, service.ProvideUsageBillingRepository(lanes), nil, svc, nil)
	pool.Stop()
	require.Zero(t, integrationRedis.Exists(ctx, addr).Val())
	var pending int
	var used float64
	require.NoError(t, r.db.QueryRow("SELECT quota_used,(SELECT count(*) FROM api_key_quota_delta_ledger WHERE status='pending') FROM api_keys WHERE id=$1", key).Scan(&used, &pending))
	require.Zero(t, pending)
	require.Equal(t, 7., used)
}

func TestQuotaHardeningRetiredBindings(t *testing.T) {
	ctx := context.Background()
	r, c, _, client := durableBillingFixture(t)
	run := func(q string, args ...any) { t.Helper(); _, err := r.db.Exec(q, args...); require.NoError(t, err) }
	for i, prefix := range []string{"app:", "sk-app.", "sk-normal"} {
		old := mustCreateApiKey(t, client, &service.APIKey{UserID: c.UserID, Key: prefix + "old", Name: "retired", Quota: 20})
		next := mustCreateApiKey(t, client, &service.APIKey{UserID: c.UserID, Key: prefix + "next", Name: "current", Quota: 20})
		if i < 2 {
			run("INSERT INTO oauth_apps(id,client_id,config,secret_hash) VALUES($1,$2,'{}','test')", i+1, prefix)
			run("INSERT INTO oauth_app_grants(id,app_id,user_id) VALUES($1,$1,$2)", i+1, c.UserID)
			run("INSERT INTO oauth_app_bindings(grant_id,api_key_id,group_id,retired_at) VALUES($1,$2,1,now()),($1,$3,1,NULL)", i+1, old.ID, next.ID)
		}
		run("UPDATE api_keys SET deleted_at=now() WHERE id=$1", old.ID)
		require.NoError(t, insertTestDelta(r, old.ID, 2.5, prefix))
		var g errgroup.Group
		for range 2 {
			g.Go(func() error {
				_, err := (&usageBillingRepository{db: r.db}).FlushAPIKeyQuotaDeltas(ctx, nil)
				return err
			})
		}
		require.NoError(t, g.Wait())
		var a, b float64
		require.NoError(t, r.db.QueryRow("SELECT a.quota_used,b.quota_used FROM api_keys a,api_keys b WHERE a.id=$1 AND b.id=$2", old.ID, next.ID).Scan(&a, &b))
		require.Equal(t, 2.5, a)
		if i < 2 {
			require.Equal(t, 2.5, b)
		} else {
			require.Zero(t, b)
		}
	}
}

func TestQuotaGatewayReservationResetRace(t *testing.T) {
	ctx := context.Background()
	r, c, _, client := durableBillingFixture(t)
	r.db.SetMaxOpenConns(24)
	repo := &apiKeyRepository{client: client, sql: r.db}
	k := &service.APIKey{ID: c.APIKeyID, UserID: c.UserID, User: &service.User{ID: c.UserID}}
	require.NoError(t, repo.LiveQuota(ctx, k))
	require.NoError(t, insertTestDelta(r, k.ID, 95, "old"))
	cache := service.NewBillingCacheService(nil, nil, nil, repo, nil, nil, &config.Config{}, nil)
	defer cache.Stop()
	var g errgroup.Group
	held := make(chan *service.InflightReservation, 1000)
	for range 1000 {
		g.Go(func() error {
			h, err := cache.ReserveGatewayQuota(ctx, k, nil, 1)
			if err == service.ErrAPIKeyQuotaExhausted {
				return nil
			}
			if err != nil {
				return err
			}
			held <- h
			return nil
		})
	}
	require.NoError(t, g.Wait())
	close(held)
	require.Len(t, held, 5)
	data, err := repo.GetRateLimitData(ctx, k.ID)
	require.NoError(t, err)
	require.Equal(t, 100., data.QuotaUsed)
	var concurrent errgroup.Group
	for i := range 20 {
		concurrent.Go(func() error {
			cmd := c
			cmd.QuotaEpoch = k.QuotaEpoch
			cmd.RequestID = fmt.Sprint(i)
			cmd.APIKeyRateLimitCost = 1
			_, err := r.Apply(ctx, &cmd)
			return err
		})
	}
	concurrent.Go(func() error {
		return repo.Update(ctx, &service.APIKey{ID: k.ID}, service.APIKeyUpdateFields{QuotaUsed: true})
	})
	concurrent.Go(func() error { _, err := r.FlushAPIKeyQuotaDeltas(ctx, nil); return err })
	require.NoError(t, concurrent.Wait())
	_, err = r.FlushAPIKeyQuotaDeltas(ctx, nil)
	require.NoError(t, err)
	data, err = repo.GetRateLimitData(ctx, k.ID)
	require.NoError(t, err)
	require.Zero(t, data.QuotaUsed)
	require.Equal(t, 20., data.Usage1d)
	for h := range held {
		h.HandlerDone()
	}
	require.NoError(t, repo.LiveQuota(ctx, k))
	require.Equal(t, int64(1), *k.QuotaEpoch)
	h, err := cache.ReserveGatewayQuota(ctx, k, nil, 5)
	require.NoError(t, err)
	done := h.Acquire()
	h.HandlerDone()
	data, err = repo.GetRateLimitData(ctx, k.ID)
	require.NoError(t, err)
	require.Equal(t, 5., data.QuotaUsed)
	done()
	data, err = repo.GetRateLimitData(ctx, k.ID)
	require.NoError(t, err)
	require.Zero(t, data.QuotaUsed)
}
