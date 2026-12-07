//go:build vipcreditpaymentintegration

package repository_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Observe after the real repository SQL, retaining its result and the real
// transaction context. No balance operation is implemented by this adapter.
type creditAdminUsers struct {
	service.UserRepository
	afterChange func(context.Context) error
}

func (r *creditAdminUsers) AdjustBalance(ctx context.Context, uid int64, delta float64) (service.BalanceChange, error) {
	change, err := r.UserRepository.AdjustBalance(ctx, uid, delta)
	if err == nil && r.afterChange != nil {
		err = r.afterChange(ctx)
	}
	return change, err
}

func (r *creditAdminUsers) SetBalance(ctx context.Context, uid int64, value float64) (service.BalanceChange, error) {
	change, err := r.UserRepository.SetBalance(ctx, uid, value)
	if err == nil && r.afterChange != nil {
		err = r.afterChange(ctx)
	}
	return change, err
}

type creditAdminFixture struct {
	db         *sql.DB
	client     *dbent.Client
	users      *creditAdminUsers
	userID     int64
	neighborID int64
	actorID    int64
	keyID      int64
	adminToken string
	userToken  string
	credential string
	router     *gin.Engine
	admission  *gin.Engine
	billing    *service.BillingCacheService
	cache      service.BillingCache
}

func newCreditAdminFixture(t *testing.T, db *sql.DB, rdb *redis.Client, mode string) *creditAdminFixture {
	t.Helper()
	ctx := context.Background()
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	createUser := func(label, role string, balance float64) *dbent.User {
		u, err := client.User.Create().SetEmail(fmt.Sprintf("vip-admin-%s-%d@example.invalid", label, time.Now().UnixNano())).
			SetPasswordHash("fixture-only").SetRole(role).SetBalance(balance).Save(ctx)
		require.NoError(t, err)
		return u
	}
	target := createUser("target", service.RoleUser, 0)
	neighbor := createUser("neighbor", service.RoleUser, 7)
	actor := createUser("actor", service.RoleAdmin, 0)
	users := &creditAdminUsers{UserRepository: repository.NewUserRepository(client, db)}
	keyRepo := repository.NewAPIKeyRepository(client, db)
	credential := fmt.Sprintf("sk-vip-admin-entry-%d", target.ID)
	key, err := client.APIKey.Create().SetUserID(target.ID).SetKey(credential).SetName("admin-entry").SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "isolated-vip-admin-jwt-fixture", ExpireHour: 1}}
	// Exercise the supported enforcement mode, including the missing-key guard.
	cfg.Idempotency.ObserveOnly = false
	cache := repository.NewBillingCache(rdb)
	billing := service.NewBillingCacheService(cache, users, nil, keyRepo, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	keys := service.NewAPIKeyService(keyRepo, users, repository.NewGroupRepository(client, db), nil, repository.NewUserGroupRateRepository(db), nil, cfg)
	autoCredit := repository.NewAutoCreditRepository(db)
	keys.SetAutoCredit(autoCredit, billing)
	if mode != "missing" {
		enabled := mode == "enabled"
		_, err := autoCredit.Save(ctx, target.ID, actor.ID, service.AutoCreditPatch{Enabled: &enabled,
			Threshold: json.RawMessage(`"100"`), Amount: json.RawMessage(`"2"`), Cap: json.RawMessage(`"2"`)})
		require.NoError(t, err)
	}
	settings := service.NewSettingService(repository.NewSettingRepository(client), cfg)
	auth := service.NewAuthService(client, users, nil, nil, cfg, settings, nil, nil, nil, nil, nil, nil, nil)
	token := func(uid int64) string {
		u, err := users.GetByID(ctx, uid)
		require.NoError(t, err)
		value, err := auth.GenerateToken(ctx, u)
		require.NoError(t, err)
		return value
	}
	lottery := service.NewLotteryService(client, users, nil, billing, keys, settings)
	// Use the same provider as wire_gen: its transaction persists the admin
	// adjustment and operation identity with AdjustBalance/SetBalance.
	admin := service.ProvideAdminService(cfg, users, nil, nil, nil, keyRepo, repository.NewRedeemCodeRepository(client), nil,
		nil, billing, nil, nil, keys, client, settings, nil, nil, nil, nil, nil, nil, nil, nil, lottery, nil, nil)
	h := adminhandler.NewUserHandler(admin, nil, nil, cache, nil, nil, settings)
	router := gin.New()
	router.Use(gin.HandlerFunc(middleware.NewAdminAuthMiddleware(auth, service.NewUserService(users, nil, keys, cache), settings, nil)))
	router.POST("/api/v1/admin/users/:id/balance", h.UpdateBalance)
	admission := gin.New()
	admission.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
	admission.POST("/v1/messages", func(c *gin.Context) { c.Status(http.StatusOK) })
	require.NoError(t, cache.SetUserBalance(ctx, target.ID, 0))
	return &creditAdminFixture{db: db, client: client, users: users, userID: target.ID, neighborID: neighbor.ID, actorID: actor.ID, keyID: key.ID,
		adminToken: token(actor.ID), userToken: token(target.ID), credential: credential, router: router, admission: admission, billing: billing, cache: cache}
}

func (f *creditAdminFixture) update(ctx context.Context, uid int64, token, key, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/balance", uid), strings.NewReader(body)).WithContext(ctx)
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	f.router.ServeHTTP(w, r)
	return w
}

func (f *creditAdminFixture) assertMoney(t *testing.T, balance, adjustment string, records int, credit string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var got, recharged, neighbor, actor, delta, issued string
	var count int
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT balance::text,total_recharged::text FROM users WHERE id=$1`, f.userID).Scan(&got, &recharged))
	require.Equal(t, balance, got)
	// Admin AdjustBalance/SetBalance do not call the paid-recharge primitive.
	require.Equal(t, "0.00000000", recharged)
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT balance::text FROM users WHERE id=$1`, f.neighborID).Scan(&neighbor))
	require.Equal(t, "7.00000000", neighbor)
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT balance::text FROM users WHERE id=$1`, f.actorID).Scan(&actor))
	require.Equal(t, "0.00000000", actor, "admin credentials must not redirect target funds to the actor")
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(value),0)::numeric(20,8)::text FROM redeem_codes WHERE used_by=$1 AND type=$2 AND status='used'`, f.userID, service.AdjustmentTypeAdminBalance).Scan(&count, &delta))
	require.Equal(t, records, count)
	require.Equal(t, adjustment, delta)
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT COALESCE(sum(amount),0)::numeric(20,8)::text FROM auto_credit_ledger WHERE user_id=$1`, f.userID).Scan(&issued))
	require.Equal(t, credit, issued)
	if credit == "0.00000000" {
		require.NoError(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM auto_credit_cache_outbox WHERE user_id=$1`, f.userID).Scan(&count))
		require.Zero(t, count, "admin operations and ineligible checks must not fabricate automatic-credit receipts")
	}
}

func (f *creditAdminFixture) rejection(ctx context.Context) error {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+f.credential)
	f.admission.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "INSUFFICIENT_BALANCE") {
		return fmt.Errorf("admin-held user lock: auth=%d %s", w.Code, w.Body.String())
	}
	if err := f.billing.CheckBillingEligibility(ctx, &service.User{ID: f.userID, Status: service.StatusActive}, nil, nil, nil, ""); err != service.ErrInsufficientBalance {
		return fmt.Errorf("admin-held user lock: billing=%v", err)
	}
	return nil
}

// The handler's default coordinator is process-global in production. Restore
// the previous value, and keep these isolated-job tests sequential.
func creditAdminIdempotency(t *testing.T, db *sql.DB) {
	t.Helper()
	previous := service.DefaultIdempotencyCoordinator()
	cfg := service.DefaultIdempotencyConfig()
	cfg.ObserveOnly = false
	service.SetDefaultIdempotencyCoordinator(service.NewIdempotencyCoordinator(repository.NewIdempotencyRepository(nil, db), cfg))
	t.Cleanup(func() { service.SetDefaultIdempotencyCoordinator(previous) })
}

// Start an actual authenticated HTTP operation and pause after real repository
// SQL, before the production admin transaction commits. The returned PID is
// the PostgreSQL lock owner, usable for a deterministic enabled-path waiter.
func (f *creditAdminFixture) startAdd(t *testing.T, ctx context.Context, key string) (int, func(), <-chan *httptest.ResponseRecorder) {
	t.Helper()
	entered, release, finished := make(chan int, 1), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f.users.afterChange = func(execCtx context.Context) error {
		tx := dbent.TxFromContext(execCtx)
		if tx == nil {
			return fmt.Errorf("production admin provider must carry its transaction to the real balance repository")
		}
		rows, err := tx.Client().QueryContext(execCtx, `SELECT pg_backend_pid()`)
		if err != nil {
			return err
		}
		var pid int
		if !rows.Next() {
			_ = rows.Close()
			return fmt.Errorf("admin transaction backend PID unavailable")
		}
		err = rows.Scan(&pid)
		_ = rows.Close()
		if err != nil {
			return err
		}
		entered <- pid
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-release:
			return nil
		case <-timer.C:
			return fmt.Errorf("admin admission barrier exceeded its bound")
		case <-execCtx.Done():
			return execCtx.Err()
		}
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		defer close(finished)
		result <- f.update(ctx, f.userID, f.adminToken, key, `{"balance":10,"operation":"add","notes":"isolated-admin-entry"}`)
	}()
	t.Cleanup(func() {
		unblock()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Error("admin request did not finish before fixture cleanup")
		}
	})
	select {
	case pid := <-entered:
		return pid, unblock, result
	case response := <-result:
		t.Fatalf("admin never reached real balance SQL: %d %s", response.Code, response.Body.String())
	case <-ctx.Done():
		t.Fatal("admin operation failed to reach the balance transaction")
	}
	return 0, unblock, result
}

func TestVipCreditPaymentAdminBalanceEntry(t *testing.T) {
	db, rdb := creditPaymentDB(t)
	creditAdminIdempotency(t, db)
	for _, mode := range []string{"missing", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			f := newCreditAdminFixture(t, db, rdb, mode)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			key := fmt.Sprintf("admin-add-%d", f.userID)
			body := `{"balance":10,"operation":"add","notes":"isolated-admin-entry"}`
			for _, token := range []string{"", f.userToken} {
				response := f.update(ctx, f.userID, token, key, body)
				want := http.StatusUnauthorized
				if token != "" {
					want = http.StatusForbidden
				}
				require.Equal(t, want, response.Code, response.Body.String())
			}
			f.assertMoney(t, "0.00000000", "0.00000000", 0, "0.00000000")
			_, unblock, result := f.startAdd(t, ctx, key)
			defer unblock()
			f.assertMoney(t, "0.00000000", "0.00000000", 0, "0.00000000")
			checkCtx, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			for range 10 {
				require.NoError(t, f.rejection(checkCtx), "ineligible auth/billing must reject while actual admin SQL holds the user lock")
			}
			stop()
			cached, err := f.cache.GetUserBalance(ctx, f.userID)
			require.NoError(t, err)
			require.Zero(t, cached)
			inProgress := f.update(ctx, f.userID, f.adminToken, key, body)
			require.Equal(t, http.StatusConflict, inProgress.Code, inProgress.Body.String())
			require.Contains(t, inProgress.Body.String(), "IDEMPOTENCY_IN_PROGRESS")
			unblock()
			var first *httptest.ResponseRecorder
			select {
			case first = <-result:
			case <-ctx.Done():
				t.Fatal("admin add did not complete within its bound")
			}
			require.Equal(t, http.StatusOK, first.Code, first.Body.String())
			f.assertMoney(t, "10.00000000", "10.00000000", 1, "0.00000000")
			_, err = f.cache.GetUserBalance(ctx, f.userID)
			require.ErrorIs(t, err, redis.Nil, "committed admin adjustment invalidates cached balance")
			replay := f.update(ctx, f.userID, f.adminToken, key, body)
			require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
			require.Equal(t, "true", replay.Header().Get("X-Idempotency-Replayed"))
			require.JSONEq(t, first.Body.String(), replay.Body.String())
			var status string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT status FROM idempotency_records WHERE scope=$1 AND idempotency_key_hash=$2`, "admin.users.balance.update", service.HashIdempotencyKey(key)).Scan(&status))
			require.Equal(t, service.IdempotencyStatusSucceeded, status)
			require.NoError(t, f.cache.SetUserBalance(ctx, f.userID, 10))
			conflict := f.update(ctx, f.userID, f.adminToken, key, `{"balance":11,"operation":"add","notes":"isolated-admin-entry"}`)
			require.Equal(t, http.StatusConflict, conflict.Code, conflict.Body.String())
			require.Contains(t, conflict.Body.String(), "IDEMPOTENCY_KEY_CONFLICT")
			foreign := f.update(ctx, f.neighborID, f.adminToken, key, body)
			require.Equal(t, http.StatusConflict, foreign.Code, foreign.Body.String())
			require.Contains(t, foreign.Body.String(), "IDEMPOTENCY_KEY_CONFLICT")
			for _, input := range []struct {
				key, body, reason string
			}{
				{"", body, "IDEMPOTENCY_KEY_REQUIRED"},
				{key + "-negative", `{"balance":11,"operation":"subtract"}`, "BALANCE_NEGATIVE"},
				{key + "-invalid", `{"balance":1,"operation":"multiply"}`, "Invalid request"},
			} {
				response := f.update(ctx, f.userID, f.adminToken, input.key, input.body)
				require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				require.Contains(t, response.Body.String(), input.reason)
			}
			f.assertMoney(t, "10.00000000", "10.00000000", 1, "0.00000000")
			cached, err = f.cache.GetUserBalance(ctx, f.userID)
			require.NoError(t, err)
			require.Equal(t, 10.0, cached, "rejected mutations must not invalidate the balance cache")
			// The repository adapter remains real for normal subtract and set.
			f.users.afterChange = nil
			for _, operation := range []struct {
				op, amount, balance, delta string
				records                    int
			}{
				{"subtract", "3", "7.00000000", "7.00000000", 2},
				{"set", "4", "4.00000000", "4.00000000", 3},
			} {
				require.NoError(t, f.cache.SetUserBalance(ctx, f.userID, 99))
				response := f.update(ctx, f.userID, f.adminToken, key+"-"+operation.op, fmt.Sprintf(`{"balance":%s,"operation":%q}`, operation.amount, operation.op))
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				f.assertMoney(t, operation.balance, operation.delta, operation.records, "0.00000000")
				_, err := f.cache.GetUserBalance(ctx, f.userID)
				require.ErrorIs(t, err, redis.Nil)
			}
			// Authorization is checked again before serving a stored success.
			require.Equal(t, http.StatusForbidden, f.update(ctx, f.userID, f.userToken, key, body).Code)
			_, err = f.client.User.UpdateOneID(f.actorID).SetStatus(service.StatusDisabled).Save(ctx)
			require.NoError(t, err)
			revoked := f.update(ctx, f.userID, f.adminToken, key, body)
			require.Equal(t, http.StatusUnauthorized, revoked.Code, revoked.Body.String())
			require.Contains(t, revoked.Body.String(), "USER_INACTIVE")
			f.assertMoney(t, "4.00000000", "4.00000000", 3, "0.00000000")
		})
	}
}

func TestVipCreditPaymentAdminEnabledCreditSerializes(t *testing.T) {
	db, rdb := creditPaymentDB(t)
	creditAdminIdempotency(t, db)
	f := newCreditAdminFixture(t, db, rdb, "enabled")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pid, unblock, adminResult := f.startAdd(t, ctx, fmt.Sprintf("admin-enabled-%d", f.userID))
	defer unblock()
	type evaluation struct {
		result *service.AutoCreditResult
		err    error
	}
	evaluated := make(chan evaluation, 1)
	evaluationFinished := make(chan struct{})
	autoCredit := repository.NewAutoCreditRepository(db)
	go func() {
		defer close(evaluationFinished)
		result, err := autoCredit.EvaluateAdmission(ctx, f.userID, f.keyID)
		evaluated <- evaluation{result, err}
	}()
	t.Cleanup(func() {
		unblock()
		select {
		case <-evaluationFinished:
		case <-time.After(10 * time.Second):
			t.Error("credit evaluator did not finish before fixture cleanup")
		}
	})
	require.Eventually(t, func() bool {
		var blocked bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked)
		return err == nil && blocked
	}, 2*time.Second, 10*time.Millisecond, "enabled credit must wait for the real admin transaction's user lock")
	unblock()
	select {
	case response := <-adminResult:
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	case <-ctx.Done():
		t.Fatal("enabled control: admin request exceeded its bound")
	}
	select {
	case got := <-evaluated:
		require.NoError(t, got.err)
		require.True(t, got.result.Issued)
		require.Equal(t, "12.00000000", got.result.Balance, "credit must use the committed admin balance")
	case <-ctx.Done():
		t.Fatal("enabled control: credit evaluator exceeded its bound")
	}
	duplicate, err := autoCredit.EvaluateAdmission(ctx, f.userID, f.keyID)
	require.NoError(t, err)
	require.False(t, duplicate.Issued, "the same epoch must not issue credit twice")
	f.assertMoney(t, "12.00000000", "10.00000000", 1, "2.00000000")
}
