//go:build vipcreditpaymentintegration

package repository_test

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// This tag/job has its own PostgreSQL database and Redis service. It never
// initializes the shared vipcreditintegration fixture, changes global settings,
// flushes Redis, or installs hooks on a client used by another scenario.
func creditPaymentDB(t *testing.T) (*sql.DB, *redis.Client) {
	t.Helper()
	dsn := os.Getenv("VIP_CREDIT_PAYMENT_TEST_DSN")
	require.NotEmpty(t, dsn, "explicit isolated payment PostgreSQL DSN required")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var name string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&name))
	require.Equal(t, "vip_credit_payment_test", name, "payment regression requires its dedicated disposable database")
	require.NoError(t, repository.ApplyMigrations(ctx, db))
	addr := os.Getenv("VIP_CREDIT_PAYMENT_TEST_REDIS_ADDR")
	require.NotEmpty(t, addr, "explicit isolated payment Redis address required")
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = rdb.Close() })
	require.NoError(t, rdb.Ping(ctx).Err())
	return db, rdb
}

type creditPaymentFixture struct {
	db         *sql.DB
	client     *dbent.Client
	userID     int64
	neighborID int64
	order      *dbent.PaymentOrder
	billing    *service.BillingCacheService
	cache      service.BillingCache
	admission  *gin.Engine
	webhook    *handler.PaymentWebhookHandler
	credential string
	token      string
}

func newCreditPaymentFixture(t *testing.T, db *sql.DB, rdb *redis.Client, disabled bool) *creditPaymentFixture {
	t.Helper()
	ctx := context.Background()
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	// The client shares the fixture pool; creditPaymentDB owns its lifetime.
	user, err := client.User.Create().SetEmail(fmt.Sprintf("payment-%d@example.invalid", time.Now().UnixNano())).SetPasswordHash("fixture-only").Save(ctx)
	require.NoError(t, err)
	neighbor, err := client.User.Create().SetEmail(fmt.Sprintf("payment-neighbor-%d@example.invalid", user.ID)).SetPasswordHash("fixture-only").SetBalance(7).Save(ctx)
	require.NoError(t, err)
	autoCredit := repository.NewAutoCreditRepository(db)
	if disabled {
		enabled := false
		_, err := autoCredit.Save(ctx, user.ID, user.ID, service.AutoCreditPatch{Enabled: &enabled})
		require.NoError(t, err)
	}
	credential := fmt.Sprintf("sk-vip-payment-fixture-%d", user.ID)
	_, err = client.APIKey.Create().SetUserID(user.ID).SetKey(credential).SetName("payment-admission").SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	users := repository.NewUserRepository(client, db)
	keyRepo := repository.NewAPIKeyRepository(client, db)
	cfg := &config.Config{}
	cache := repository.NewBillingCache(rdb)
	billing := service.NewBillingCacheService(cache, users, nil, keyRepo, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	keys := service.NewAPIKeyService(keyRepo, users, repository.NewGroupRepository(client, db), nil, repository.NewUserGroupRateRepository(db), nil, cfg)
	keys.SetAutoCredit(autoCredit, billing)
	admission := gin.New()
	admission.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
	admission.POST("/v1/messages", func(c *gin.Context) { c.Status(http.StatusOK) })
	redeems := service.NewRedeemService(repository.NewRedeemCodeRepository(client), users, nil, repository.NewRedeemCache(rdb), billing, client, keys, nil)
	// No real payment peer is contacted, including if the tested path starts
	// making an unexpected upstream call in a future change.
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected payment peer call: %s %s", r.Method, r.URL.Path)
		http.Error(w, "no external payment in fixture", http.StatusBadGateway)
	}))
	t.Cleanup(peer.Close)
	token := fmt.Sprintf("fixture-only-token-%d", user.ID)
	configSvc := service.NewPaymentConfigService(client, repository.NewSettingRepository(client), nil)
	instance, err := configSvc.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
		ProviderKey: payment.TypeBEpusdt, Name: "isolated-usdt", Enabled: true, SupportedTypes: []string{"usdt.trc20"},
		Config: map[string]string{"apiBase": peer.URL, "apiToken": token, "currency": "CNY", "notifyUrl": peer.URL + "/notify", "returnUrl": peer.URL + "/return"},
	})
	require.NoError(t, err)
	instanceID := strconv.FormatInt(instance.ID, 10)
	order, err := client.PaymentOrder.Create().SetUserID(user.ID).SetUserEmail(user.Email).SetUserName("fixture").
		SetAmount(10).SetPayAmount(28.88).SetRechargeCode(fmt.Sprintf("VIP-PAYMENT-%d", user.ID)).
		SetOutTradeNo(fmt.Sprintf("vip-payment-%d", user.ID)).SetPaymentType("usdt.trc20").
		SetProviderKey(payment.TypeBEpusdt).SetProviderInstanceID(instanceID).
		SetProviderSnapshot(map[string]any{"schema_version": 1, "provider_instance_id": instanceID, "provider_key": payment.TypeBEpusdt, "currency": "CNY"}).
		SetPaymentTradeNo(fmt.Sprintf("fixture-trade-%d", user.ID)).SetOrderType(payment.OrderTypeBalance).
		SetStatus(service.OrderStatusPending).SetExpiresAt(time.Now().Add(time.Hour)).SetClientIP("127.0.0.1").SetSrcHost("merchant.example.invalid").Save(ctx)
	require.NoError(t, err)
	registry := payment.NewRegistry()
	payments := service.NewPaymentService(client, registry, payment.NewDefaultLoadBalancer(client, nil), redeems, nil, configSvc, users, nil, nil)
	require.NoError(t, cache.SetUserBalance(ctx, user.ID, 0))
	return &creditPaymentFixture{db: db, client: client, userID: user.ID, neighborID: neighbor.ID, order: order, billing: billing, cache: cache, admission: admission,
		webhook: handler.NewPaymentWebhookHandler(payments, registry), credential: credential, token: token}
}

// A synthetic BEpusdt peer signs the actual wire fields. The real provider
// parser/verifier, pinned instance resolution and fulfillment remain in use.
func (f *creditPaymentFixture) notification(t *testing.T, change func(map[string]any)) string {
	t.Helper()
	fields := map[string]any{"order_id": f.order.OutTradeNo, "trade_id": f.order.PaymentTradeNo, "amount": "28.88", "actual_amount": "4.25", "status": 2, "fiat": "CNY", "trade_type": "usdt.trc20"}
	if change != nil {
		change(fields)
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", key, fields[key]))
	}
	sum := md5.Sum([]byte(strings.Join(parts, "&") + f.token))
	fields["signature"] = hex.EncodeToString(sum[:])
	raw, err := json.Marshal(fields)
	require.NoError(t, err)
	return string(raw)
}

func (f *creditPaymentFixture) notify(ctx context.Context, raw string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/payment/webhook/bepusdt", strings.NewReader(raw)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	f.webhook.BEpusdtNotify(c)
	return w
}

func (f *creditPaymentFixture) authenticate(ctx context.Context) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+f.credential)
	f.admission.ServeHTTP(w, r)
	return w
}

func (f *creditPaymentFixture) assertMoney(t *testing.T, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var balance, recharged, neighbor string
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT balance::text,total_recharged::text FROM users WHERE id=$1`, f.userID).Scan(&balance, &recharged))
	require.Equal(t, want, balance)
	require.Equal(t, want, recharged)
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT balance::text FROM users WHERE id=$1`, f.neighborID).Scan(&neighbor))
	require.Equal(t, "7.00000000", neighbor, "payment must credit only the order owner")
	for _, table := range []string{"auto_credit_ledger", "auto_credit_cache_outbox"} {
		var n int
		query := `SELECT count(*) FROM ` + table + ` WHERE user_id=$1`
		require.NoError(t, f.db.QueryRowContext(ctx, query, f.userID).Scan(&n))
		require.Zero(t, n, "ineligible admission must not issue credit or an invalidation receipt")
	}
}

func TestVipCreditPaymentBEpusdtFulfillment(t *testing.T) {
	db, rdb := creditPaymentDB(t)
	for _, disabled := range []bool{false, true} {
		for _, disconnect := range []bool{false, true} {
			t.Run(fmt.Sprintf("disabled_%t/disconnect_%t", disabled, disconnect), func(t *testing.T) {
				f := newCreditPaymentFixture(t, db, rdb, disabled)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				requestCtx, cancelRequest := context.WithCancel(ctx)
				defer cancelRequest()
				written, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
				var once sync.Once
				unblock := func() { once.Do(func() { close(release) }) }
				defer unblock()
				var writes atomic.Int32
				f.client.User.Use(func(next dbent.Mutator) dbent.Mutator {
					return dbent.MutateFunc(func(execCtx context.Context, m dbent.Mutation) (dbent.Value, error) {
						value, err := next.Mutate(execCtx, m)
						if err != nil || writes.Add(1) != 1 {
							return value, err
						}
						// The real UpdateBalance has executed inside the redeem
						// transaction; PostgreSQL now holds the user's write lock.
						if disconnect {
							cancelRequest()
						}
						if _, bounded := execCtx.Deadline(); !bounded || execCtx.Err() != nil {
							return nil, fmt.Errorf("validated payment execution must keep its own live deadline: %v", execCtx.Err())
						}
						close(written)
						timer := time.NewTimer(5 * time.Second)
						defer timer.Stop()
						select {
						case <-release:
							return value, nil
						case <-timer.C:
							return nil, fmt.Errorf("fixture admission barrier exceeded its bound")
						case <-execCtx.Done():
							return nil, execCtx.Err()
						}
					})
				})
				raw := f.notification(t, nil)
				result := make(chan *httptest.ResponseRecorder, 1)
				go func() { defer close(finished); result <- f.notify(requestCtx, raw) }()
				t.Cleanup(func() {
					unblock()
					select {
					case <-finished:
					case <-time.After(10 * time.Second):
						t.Error("payment worker did not finish before fixture cleanup")
					}
				})
				select {
				case <-written:
				case response := <-result:
					t.Fatalf("payment never reached its real balance transaction: %d %s", response.Code, response.Body.String())
				case <-ctx.Done():
					t.Fatal("payment did not reach its balance transaction")
				}
				f.assertMoney(t, "0.00000000") // update is not committed yet
				locked, err := rdb.Exists(ctx, "redeem:lock:"+f.order.RechargeCode).Result()
				require.NoError(t, err)
				require.EqualValues(t, 1, locked, "fulfillment must exercise the real Redis redeem lock")
				started := time.Now()
				checks := make(chan error, 2)
				for _, entry := range []string{"auth", "billing"} {
					go func() {
						checkCtx, stop := context.WithTimeout(ctx, time.Second)
						defer stop()
						for range 10 {
							if entry == "auth" {
								response := f.authenticate(checkCtx)
								if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "INSUFFICIENT_BALANCE") {
									checks <- fmt.Errorf("auth during payment write lock: %d %s", response.Code, response.Body.String())
									return
								}
							} else {
								user := &service.User{ID: f.userID, Status: service.StatusActive}
								if err := f.billing.CheckBillingEligibility(checkCtx, user, nil, nil, nil, ""); err != service.ErrInsufficientBalance {
									checks <- fmt.Errorf("billing during payment write lock: %v", err)
									return
								}
							}
						}
						checks <- nil
					}()
				}
				for range 2 {
					select {
					case err := <-checks:
						require.NoError(t, err, "ineligible admission must finish while actual payment fulfillment owns the user lock")
					case <-ctx.Done():
						t.Fatal("admission checks exceeded the payment overlap bound")
					}
				}
				t.Logf("20 real auth/billing rejections during uncommitted USDT fulfillment: %s", time.Since(started))
				cached, err := f.cache.GetUserBalance(ctx, f.userID)
				require.NoError(t, err)
				require.Zero(t, cached, "rejected admissions must not invalidate the balance cache")
				unblock()
				var response *httptest.ResponseRecorder
				select {
				case response = <-result:
				case <-ctx.Done():
					t.Fatal("payment did not complete within the fixture bound")
				}
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				require.Equal(t, "success", response.Body.String())
				if disconnect {
					require.ErrorIs(t, requestCtx.Err(), context.Canceled)
				}
				duplicate := f.notify(ctx, raw)
				require.Equal(t, http.StatusOK, duplicate.Code, duplicate.Body.String())
				require.Equal(t, "success", duplicate.Body.String())
				require.EqualValues(t, 1, writes.Load(), "duplicate signed callbacks must not recredit")
				locked, err = rdb.Exists(ctx, "redeem:lock:"+f.order.RechargeCode).Result()
				require.NoError(t, err)
				require.Zero(t, locked, "completed fulfillment must release the redeem lock")
				f.assertMoney(t, "10.00000000") // neither fiat 28.88 nor crypto 4.25
				current, err := f.client.PaymentOrder.Get(ctx, f.order.ID)
				require.NoError(t, err)
				require.Equal(t, service.OrderStatusCompleted, current.Status)
				require.NotNil(t, current.PaidAt)
				require.NotNil(t, current.CompletedAt)
				var codeCount, paidCount, completedCount int
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM redeem_codes WHERE code=$1 AND status='used' AND used_by=$2 AND type='balance' AND value=10`, f.order.RechargeCode, f.userID).Scan(&codeCount))
				require.Equal(t, 1, codeCount, "one original redeem must belong to the payment owner")
				require.NoError(t, db.QueryRow(`SELECT count(*) FILTER(WHERE action='ORDER_PAID'),count(*) FILTER(WHERE action='RECHARGE_SUCCESS') FROM payment_audit_logs WHERE order_id=$1`, strconv.FormatInt(f.order.ID, 10)).Scan(&paidCount, &completedCount))
				require.Equal(t, 1, paidCount)
				require.Equal(t, 1, completedCount)
				require.Eventually(t, func() bool {
					_, err := f.cache.GetUserBalance(ctx, f.userID)
					return err == redis.Nil
				}, 2*time.Second, 10*time.Millisecond, "committed payment must invalidate stale balance cache")
				require.Equal(t, http.StatusOK, f.authenticate(ctx).Code, "committed recharge must restore real auth admission")
				balance, err := f.billing.GetUserBalance(ctx, f.userID)
				require.NoError(t, err)
				require.Equal(t, 10.0, balance)
			})
		}
	}
}

func TestVipCreditPaymentBEpusdtRejectsInvalidNotification(t *testing.T) {
	db, rdb := creditPaymentDB(t)
	for _, scenario := range []string{"signature", "fiat_amount", "trade", "network", "currency"} {
		t.Run(scenario, func(t *testing.T) {
			f := newCreditPaymentFixture(t, db, rdb, true)
			raw := f.notification(t, func(fields map[string]any) {
				switch scenario {
				case "fiat_amount":
					fields["amount"] = "4.25"
				case "trade":
					fields["trade_id"] = "foreign-fixture-trade"
				case "network":
					fields["trade_type"] = "usdt.erc20"
				case "currency":
					fields["fiat"] = "USD"
				}
			})
			if scenario == "signature" {
				raw = strings.Replace(raw, `"actual_amount":"4.25"`, `"actual_amount":"9.99"`, 1)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			response := f.notify(ctx, raw)
			if scenario == "signature" || scenario == "currency" {
				require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				require.Equal(t, "verify failed", response.Body.String())
			} else {
				require.Equal(t, http.StatusInternalServerError, response.Code, response.Body.String())
				require.Equal(t, "handle failed", response.Body.String())
			}
			f.assertMoney(t, "0.00000000")
			current, err := f.client.PaymentOrder.Get(ctx, f.order.ID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusPending, current.Status)
			require.Nil(t, current.PaidAt)
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM redeem_codes WHERE code=$1`, f.order.RechargeCode).Scan(&n))
			require.Zero(t, n, "rejected notification must not create a redeem")
			cached, err := f.cache.GetUserBalance(ctx, f.userID)
			require.NoError(t, err)
			require.Zero(t, cached)
		})
	}
}
