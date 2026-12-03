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
