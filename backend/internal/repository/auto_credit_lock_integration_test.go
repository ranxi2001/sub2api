//go:build vipcreditintegration

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Real production repositories and both admission entry points, with fake users
// in the explicitly configured disposable PostgreSQL database.
func creditLockAdmission(t *testing.T, db *sql.DB, uid int64) (service.UserRepository, map[string]func(context.Context) error) {
	t.Helper()
	credential := fmt.Sprintf("sk-credit-lock-fixture-%d", uid)
	var keyID int64
	require.NoError(t, db.QueryRow(`INSERT INTO api_keys(user_id,key,name) VALUES($1,$2,'lock-fixture') RETURNING id`, uid, credential).Scan(&keyID))
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	users := NewUserRepository(client, db)
	keyRepo := NewAPIKeyRepository(client, db)
	cfg := &config.Config{}
	repo := NewAutoCreditRepository(db)
	billing := service.NewBillingCacheService(nil, users, nil, keyRepo, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	keys := service.NewAPIKeyService(keyRepo, users, NewGroupRepository(client, db), nil, NewUserGroupRateRepository(db), nil, cfg)
	keys.SetAutoCredit(repo, billing)
	engine := gin.New()
	engine.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
	engine.POST("/v1/messages", func(c *gin.Context) { c.Status(200) })
	user := &service.User{ID: uid, Status: service.StatusActive}
	key := &service.APIKey{ID: keyID, UserID: uid, Status: service.StatusActive, User: user}
	noIssue := func(result *service.AutoCreditResult, err error) error {
		if err != nil {
			return err
		}
		if result == nil || result.Issued {
			return fmt.Errorf("ineligible admission must return a non-issuing result: %+v", result)
		}
		return nil
	}
	return users, map[string]func(context.Context) error{
		"evaluate":           func(ctx context.Context) error { return noIssue(repo.Evaluate(ctx, uid)) },
		"evaluate_admission": func(ctx context.Context) error { return noIssue(repo.EvaluateAdmission(ctx, uid, keyID)) },
		"auth": func(ctx context.Context) error {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/v1/messages", nil).WithContext(ctx)
			r.Header.Set("Authorization", "Bearer "+credential)
			engine.ServeHTTP(w, r)
			if w.Code != 403 {
				return fmt.Errorf("want insufficient-balance HTTP 403, got %d: %s", w.Code, w.Body.String())
			}
			return nil
		},
		"billing": func(ctx context.Context) error {
			err := billing.CheckBillingEligibility(ctx, user, key, nil, nil, "")
			if err != service.ErrInsufficientBalance {
				return fmt.Errorf("want insufficient balance, got %v", err)
			}
			return nil
		},
	}
}

func TestVipCreditIneligibleAdmissionDoesNotLock(t *testing.T) {
	db := creditDB(t)
	for _, configured := range []bool{false, true} {
		name := "missing"
		if configured {
			name = "disabled"
		}
		t.Run(name, func(t *testing.T) {
			uid := creditUser(t, db, "0")
			if configured {
				configureCredit(t, db, uid, "1", "2", "4")
				_, err := NewAutoCreditRepository(db).Save(context.Background(), uid, uid, service.AutoCreditPatch{Version: 1, Enabled: boolPtr(false)})
				require.NoError(t, err)
			}
			_, entries := creditLockAdmission(t, db, uid)
			for _, entry := range []string{"evaluate", "evaluate_admission", "auth", "billing"} {
				t.Run(entry, func(t *testing.T) {
					tx, err := db.BeginTx(context.Background(), nil)
					require.NoError(t, err)
					defer tx.Rollback()
					_, _, err = lockAutoCreditUser(context.Background(), tx, uid)
					require.NoError(t, err)
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					defer cancel()
					started := time.Now()
					err = entries[entry](ctx)
					t.Logf("held users write lock: entry=%s elapsed=%s result=%v", entry, time.Since(started), err)
					require.NoError(t, err, "VIP_NO_WRITE_LOCK: missing/disabled credit must reject normally while the recharge row is locked")
				})
			}
		})
	}
}

func TestVipCreditIneligibleConcurrentRecharge(t *testing.T) {
	db := creditDB(t)
	for _, configured := range []bool{false, true} {
		t.Run(fmt.Sprintf("configured_%t", configured), func(t *testing.T) {
			uid := creditUser(t, db, "-1000")
			if configured {
				_, err := NewAutoCreditRepository(db).Save(context.Background(), uid, uid, service.AutoCreditPatch{Enabled: boolPtr(false)})
				require.NoError(t, err)
			}
			users, entries := creditLockAdmission(t, db, uid)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			start := make(chan struct{})
			errs := make(chan error, 5)
			var wg sync.WaitGroup
			for _, entry := range []string{"auth", "billing", "auth", "billing"} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					for range 20 {
						if err := entries[entry](ctx); err != nil {
							errs <- err
							return
						}
					}
				}()
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for range 10 {
					if err := users.UpdateBalance(ctx, uid, 1); err != nil {
						errs <- err
						return
					}
				}
			}()
			started := time.Now()
			close(start)
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err, "concurrent recharge and low-balance rejection must finish within the bound")
			}
			t.Logf("80 low-balance checks and 10 UpdateBalance recharges: %s", time.Since(started))
			var balance, recharged string
			require.NoError(t, db.QueryRow(`SELECT balance::text,total_recharged::text FROM users WHERE id=$1`, uid).Scan(&balance, &recharged))
			require.Equal(t, "-990.00000000", balance)
			require.Equal(t, "10.00000000", recharged)
			for _, table := range []string{"auto_credit_ledger", "auto_credit_cache_outbox"} {
				var n int
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM `+table+` WHERE user_id=$1`, uid).Scan(&n))
				require.Zero(t, n, "ineligible checks must not issue money or invalidate the cache")
			}
		})
	}
}

func TestVipCreditAdmissionGuardSemantics(t *testing.T) {
	db := creditDB(t)
	for _, mode := range []string{"missing", "disabled", "enabled"} {
		for _, guard := range []string{"invalid_key", "missing_key", "foreign_key", "deleted_key", "disabled_key", "expired_key", "exhausted_key", "disabled_user", "deleted_user", "missing_user"} {
			t.Run(mode+"/"+guard, func(t *testing.T) {
				uid := creditUser(t, db, "0")
				if mode != "missing" {
					configureCredit(t, db, uid, "1", "2", "4")
					if mode == "disabled" {
						_, err := NewAutoCreditRepository(db).Save(context.Background(), uid, uid, service.AutoCreditPatch{Version: 1, Enabled: boolPtr(false)})
						require.NoError(t, err)
					}
				}
				var kid int64
				require.NoError(t, db.QueryRow(`INSERT INTO api_keys(user_id,key,name) VALUES($1,$2,'guard') RETURNING id`, uid, fmt.Sprintf("sk-lock-guard-%d", uid)).Scan(&kid))
				wantErr := error(nil)
				var err error
				switch guard {
				case "invalid_key":
					kid = 0
					wantErr = service.ErrAutoCreditInvalid
				case "missing_key":
					kid += 1000000000
					wantErr = service.ErrAPIKeyNotFound
				case "foreign_key":
					_, err = db.Exec(`UPDATE api_keys SET user_id=$2 WHERE id=$1`, kid, creditUser(t, db, "0"))
					wantErr = service.ErrAPIKeyNotFound
				case "deleted_key":
					_, err = db.Exec(`UPDATE api_keys SET deleted_at=NOW() WHERE id=$1`, kid)
					wantErr = service.ErrAPIKeyNotFound
				case "disabled_key":
					_, err = db.Exec(`UPDATE api_keys SET status='disabled' WHERE id=$1`, kid)
				case "expired_key":
					_, err = db.Exec(`UPDATE api_keys SET expires_at=NOW()-INTERVAL '1 second' WHERE id=$1`, kid)
				case "exhausted_key":
					_, err = db.Exec(`UPDATE api_keys SET quota=1,quota_used=1 WHERE id=$1`, kid)
				case "disabled_user":
					_, err = db.Exec(`UPDATE users SET status='disabled' WHERE id=$1`, uid)
				case "deleted_user":
					_, err = db.Exec(`UPDATE users SET deleted_at=NOW() WHERE id=$1`, uid)
					wantErr = service.ErrUserNotFound
				case "missing_user":
					uid += 1000000000
					wantErr = service.ErrUserNotFound
				}
				require.NoError(t, err)
				result, err := NewAutoCreditRepository(db).EvaluateAdmission(context.Background(), uid, kid)
				if wantErr != nil {
					require.ErrorIs(t, err, wantErr)
					require.Nil(t, result)
				} else {
					require.NoError(t, err)
					require.False(t, result.Issued)
					require.Equal(t, "0.00000000", result.Balance)
				}
			})
		}
	}
}

func TestVipCreditEnabledRechecksDisableAfterUserLock(t *testing.T) {
	db := creditDB(t)
	uid := creditUser(t, db, "0")
	configureCredit(t, db, uid, "1", "2", "4")
	tx, err := db.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, _, err = lockAutoCreditUser(context.Background(), tx, uid)
	require.NoError(t, err)
	var pid int
	require.NoError(t, tx.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type outcome struct {
		result *service.AutoCreditResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		r, e := NewAutoCreditRepository(db).Evaluate(ctx, uid)
		done <- outcome{r, e}
	}()
	// Observe the actual PostgreSQL waiter, not a scheduling sleep: enabled
	// credit must still wait at the users row before any monetary mutation.
	require.Eventually(t, func() bool {
		var blocked bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked)
		return err == nil && blocked
	}, 2*time.Second, 10*time.Millisecond, "enabled evaluator must wait for the users write lock")
	// Save uses this same user-root lock before updating configuration.
	_, err = tx.Exec(`UPDATE auto_credit_config SET enabled=false,version=version+1 WHERE user_id=$1`, uid)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	got := <-done
	require.NoError(t, got.err)
	require.False(t, got.result.Issued, "a preflight enabled snapshot must not issue after disable commits")
	require.Equal(t, "0.00000000", got.result.Balance)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM auto_credit_ledger WHERE user_id=$1`, uid).Scan(&count))
	require.Zero(t, count)
}

func TestVipCreditEnabledConcurrentRechargeNoLostCredit(t *testing.T) {
	db := creditDB(t)
	uid := creditUser(t, db, "0")
	configureCredit(t, db, uid, "100", "2.00000001", "2.00000001")
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	users := NewUserRepository(client, db)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := make(chan struct{})
	errs := make(chan error, 40)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, err := NewAutoCreditRepository(db).Evaluate(ctx, uid)
			errs <- err
		}()
		go func() {
			defer wg.Done()
			<-start
			errs <- users.UpdateBalance(ctx, uid, 1)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	state, err := NewAutoCreditRepository(db).Get(ctx, uid, "all")
	require.NoError(t, err)
	require.Len(t, state.Entries, 1, "concurrent admissions must issue only once in the epoch")
	require.Equal(t, "2.00000001", state.Outstanding)
	// A fresh debit epoch cannot bypass the pending credit cap.
	_, err = db.Exec(`UPDATE auto_credit_config SET debit_epoch=debit_epoch+1 WHERE user_id=$1`, uid)
	require.NoError(t, err)
	result, err := NewAutoCreditRepository(db).Evaluate(ctx, uid)
	require.NoError(t, err)
	require.False(t, result.Issued)
	require.Equal(t, "22.00000001", result.Balance, "no recharge or automatic credit may be lost")
	var recharged string
	require.NoError(t, db.QueryRow(`SELECT total_recharged::text FROM users WHERE id=$1`, uid).Scan(&recharged))
	require.Equal(t, "20.00000000", recharged, "automatic credit is not a customer payment")
}
