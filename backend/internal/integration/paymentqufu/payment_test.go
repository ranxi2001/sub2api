//go:build integration

package paymentqufu_test

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// The only network destinations in this suite are the disposable PostgreSQL
// database and the signed httptest gateway. No live merchant credentials are read.
const fixtureSecret = "0123456789abcdef0123456789abcdef"

func digest(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

type fixture struct {
	client         *dbent.Client
	order          *dbent.PaymentOrder
	user           *dbent.User
	router         *gin.Engine
	queries        atomic.Int64
	queryOverrides map[string]string // Set before concurrent callbacks begin.
}

func newFixture(t *testing.T, client *dbent.Client, db *sql.DB, status string, expires time.Time) *fixture {
	t.Helper()
	ctx := t.Context()
	f := &fixture{client: client, queryOverrides: map[string]string{}}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/pay/gateway" || r.ParseForm() != nil {
			http.Error(w, "invalid query", http.StatusBadRequest)
			return
		}
		fields := r.PostForm
		canonical := fmt.Sprintf("mchId=%s&version=%s&service=%s&timestamp=%s&charset=%s&orderNo=%s&signType=%s&key=%s", fields.Get("mchId"), fields.Get("version"), fields.Get("service"), fields.Get("timestamp"), fields.Get("charset"), fields.Get("orderNo"), fields.Get("signType"), fixtureSecret)
		if fields.Get("service") != "api.trade.order.query" || fields.Get("mchId") != "fixture-merchant" || fields.Get("orderNo") != f.order.OutTradeNo || fields.Get("sign") != digest(canonical) {
			http.Error(w, "invalid signed query", http.StatusBadRequest)
			return
		}
		f.queries.Add(1)
		response := map[string]string{"mchId": "fixture-merchant", "version": "1.0", "charset": "UTF-8", "channelType": "10", "orderNo": f.order.OutTradeNo, "tradeNo": "fixture-transaction", "orderAmount": "88.00", "orderStatus": "2", "shareTag": "1", "shareFundList": "", "signType": "MD5"}
		for k, v := range f.queryOverrides {
			response[k] = v
		}
		keys := []string{"mchId", "version", "charset", "channelType", "orderNo", "tradeNo", "orderAmount", "orderStatus", "shareTag", "shareFundList", "signType"}
		parts := make([]string, 0, len(keys)+1)
		for _, k := range keys {
			parts = append(parts, k+"="+response[k])
		}
		response["sign"] = digest(strings.Join(parts, "&") + "&key=" + fixtureSecret)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "000000", "data": response})
	}))
	t.Cleanup(gateway.Close)
	settings := repository.NewSettingRepository(client)
	configSvc := service.NewPaymentConfigService(client, settings, nil)
	provider, err := configSvc.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
		ProviderKey: payment.TypeQufu, Name: "Loopback qualification " + uuid.NewString(), Enabled: true, SupportedTypes: []string{payment.TypeAlipay},
		Config: map[string]string{"apiBase": gateway.URL + "/pay/gateway", "mchId": "fixture-merchant", "merchantKey": fixtureSecret, "notifyUrl": "https://merchant.example.test/notify", "returnUrl": "https://merchant.example.test/result", "alipayChannel": "10", "wxpayChannel": "11"},
	})
	require.NoError(t, err)
	f.user, err = client.User.Create().SetEmail(uuid.NewString() + "@example.test").SetPasswordHash("fixture-hash").SetUsername("fixture-user").SetBalance(0).Save(ctx)
	require.NoError(t, err)
	id := strconv.FormatInt(provider.ID, 10)
	f.order, err = client.PaymentOrder.Create().SetUserID(f.user.ID).SetUserEmail(f.user.Email).SetUserName(f.user.Username).
		SetAmount(88).SetPayAmount(88).SetFeeRate(0).SetRechargeCode("").SetOutTradeNo("fixture-" + uuid.NewString()).
		SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("").SetOrderType(payment.OrderTypeBalance).SetStatus(status).SetExpiresAt(expires).
		SetClientIP("127.0.0.1").SetSrcHost("merchant.example.test").SetProviderInstanceID(id).SetProviderKey(payment.TypeQufu).
		SetProviderSnapshot(map[string]any{"schema_version": 2, "provider_instance_id": id, "provider_key": "qufu", "merchant_id": "fixture-merchant", "currency": "CNY", "share_tag": "1", "share_fund_list": "", "channel_type": "10"}).Save(ctx)
	require.NoError(t, err)
	// Match production's PAY-<order id>-<suffix> format. PaymentOrder permits
	// 64 bytes, but fulfillment correctly enforces RedeemCode's 32-byte limit.
	f.order, err = client.PaymentOrder.UpdateOneID(f.order.ID).SetRechargeCode(fmt.Sprintf("PAY-%d-12345", f.order.ID)).Save(ctx)
	require.NoError(t, err)
	userRepo := repository.NewUserRepository(client, db)
	redeem := service.NewRedeemService(repository.NewRedeemCodeRepository(client), userRepo, nil, nil, nil, client, nil, nil)
	registry := payment.NewRegistry()
	payments := service.NewPaymentService(client, registry, payment.NewDefaultLoadBalancer(client, nil), redeem, nil, configSvc, userRepo, nil, nil)
	f.router = gin.New()
	hook := handler.NewPaymentWebhookHandler(payments, registry)
	f.router.GET("/api/v1/payment/webhook/5fbao", hook.QufuNotify)
	f.router.GET("/api/v1/payment/webhook/qufu", hook.QufuNotify)
	return f
}

func (f *fixture) callback(changes map[string]string) string {
	values := url.Values{"mchId": {"fixture-merchant"}, "channelType": {"10"}, "orderNo": {f.order.OutTradeNo}, "tradeNo": {"fixture-transaction"}, "orderStatus": {"2"}, "orderAmount": {"88.00"}, "orderTime": {"2026-11-29 12:00:00"}, "successTime": {"2026-11-29 12:01:00"}, "attach": {""}, "signType": {"MD5"}}
	for k, v := range changes {
		values.Set(k, v)
	}
	keys := []string{"mchId", "channelType", "orderNo", "tradeNo", "orderStatus", "orderAmount", "orderTime", "successTime", "attach", "signType"}
	parts := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, k+"="+values.Get(k))
	}
	values.Set("sign", digest(strings.Join(parts, "&")+"&key="+fixtureSecret))
	return values.Encode()
}

func (f *fixture) send(body string) *httptest.ResponseRecorder {
	return f.sendTo("/api/v1/payment/webhook/5fbao", body)
}

func (f *fixture) sendTo(path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path+"?"+body, nil)
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w
}

func (f *fixture) assertBalance(t *testing.T, want float64) {
	t.Helper()
	user, err := f.client.User.Get(t.Context(), f.user.ID)
	require.NoError(t, err)
	require.Equal(t, want, user.Balance)
}

func TestQufuPostgresWebhookQualification(t *testing.T) {
	dsn := os.Getenv("WANFUBAO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires an isolated loopback payment fixture database")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"postgres", "postgresql"}, u.Scheme)
	require.Contains(t, []string{"127.0.0.1", "localhost", "::1"}, u.Hostname())
	require.Equal(t, "/wanfubao_test", u.Path)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var name string
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT current_database()").Scan(&name))
	require.Equal(t, "wanfubao_test", name)
	require.NoError(t, repository.ApplyMigrations(t.Context(), db))
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	gin.SetMode(gin.TestMode)

	for _, status := range []string{service.OrderStatusPending, service.OrderStatusExpired} {
		t.Run("concurrent_"+status, func(t *testing.T) {
			expires := time.Now().Add(time.Hour)
			if status == service.OrderStatusExpired {
				expires = time.Now().Add(-2 * time.Hour)
			}
			f := newFixture(t, client, db, status, expires)
			body := f.callback(nil)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for range 12 {
				wg.Add(1)
				go func() { defer wg.Done(); <-start; f.send(body) }()
			}
			close(start)
			wg.Wait()
			w := f.send(body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			f.assertBalance(t, 88)
			o, err := client.PaymentOrder.Get(t.Context(), f.order.ID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusCompleted, o.Status)
			require.NotNil(t, o.PaidAt)
			require.Equal(t, "fixture-transaction", o.PaymentTradeNo)
			require.True(t, f.order.ExpiresAt.Equal(o.ExpiresAt), "recovery must retain the persisted expiry")
			rc, err := client.RedeemCode.Query().Where(redeemcode.CodeEQ(o.RechargeCode)).Only(t.Context())
			require.NoError(t, err)
			require.Equal(t, service.StatusUsed, rc.Status)
			require.NotNil(t, rc.UsedBy)
			require.Equal(t, f.user.ID, *rc.UsedBy)
			require.GreaterOrEqual(t, f.queries.Load(), int64(1))
		})
	}
	for _, tc := range []struct {
		name, status string
		age          time.Duration
	}{
		{"cancelled", service.OrderStatusCancelled, time.Minute}, {"late", service.OrderStatusExpired, 4 * time.Hour}, {"unverified_failed", service.OrderStatusFailed, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, client, db, tc.status, time.Now().Add(-tc.age))
			w := f.send(f.callback(nil))
			o, err := client.PaymentOrder.Get(t.Context(), f.order.ID)
			require.NoError(t, err)
			require.Equal(t, tc.status, o.Status)
			if tc.status == service.OrderStatusFailed {
				require.Equal(t, http.StatusOK, w.Code)
				require.NotNil(t, o.PaidAt)
				require.Equal(t, true, o.ProviderSnapshot["payment_review_required"])
				require.Equal(t, http.StatusOK, f.sendTo("/api/v1/payment/webhook/qufu", f.callback(nil)).Code)
			} else {
				require.NotEqual(t, http.StatusOK, w.Code)
				require.Nil(t, o.PaidAt)
			}
			f.assertBalance(t, 0)
		})
	}
	t.Run("signed_identity_and_amount_rejections", func(t *testing.T) {
		for _, tc := range []struct{ key, value string }{{"mchId", "foreign-merchant"}, {"channelType", "11"}, {"orderAmount", "88.01"}, {"tradeNo", "foreign-transaction"}, {"orderNo", "foreign-order"}, {"shareTag", "0"}} {
			t.Run(tc.key, func(t *testing.T) {
				f := newFixture(t, client, db, service.OrderStatusPending, time.Now().Add(time.Hour))
				f.queryOverrides[tc.key] = tc.value
				// A valid signature alone does not establish the order, merchant,
				// amount, channel or split policy stored by this application.
				changes := map[string]string{}
				if tc.key != "shareTag" {
					changes[tc.key] = tc.value
				}
				if tc.key == "tradeNo" {
					_, err = client.PaymentOrder.UpdateOneID(f.order.ID).SetPaymentTradeNo("original-transaction").Save(t.Context())
					require.NoError(t, err)
				}
				f.send(f.callback(changes))
				f.assertBalance(t, 0)
				o, err := client.PaymentOrder.Get(t.Context(), f.order.ID)
				require.NoError(t, err)
				require.Equal(t, service.OrderStatusPending, o.Status)
			})
		}
	})
	t.Run("forgery_and_duplicate_field", func(t *testing.T) {
		f := newFixture(t, client, db, service.OrderStatusPending, time.Now().Add(time.Hour))
		body := f.callback(nil)
		for _, bad := range []string{body + "&orderAmount=0.01", strings.Replace(body, "sign=", "sign=bad", 1)} {
			require.NotEqual(t, http.StatusOK, f.send(bad).Code)
		}
		require.Zero(t, f.queries.Load())
		f.assertBalance(t, 0)
	})
	t.Run("failed_balance_transaction_recovers_once", func(t *testing.T) {
		f := newFixture(t, client, db, service.OrderStatusPending, time.Now().Add(time.Hour))
		_, err := db.ExecContext(t.Context(), fmt.Sprintf("ALTER TABLE users ADD CONSTRAINT fixture_qufu_failure CHECK (id <> %d OR balance < 88) NOT VALID", f.user.ID))
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = db.Exec("ALTER TABLE users DROP CONSTRAINT IF EXISTS fixture_qufu_failure") })
		require.NotEqual(t, http.StatusOK, f.send(f.callback(nil)).Code)
		f.assertBalance(t, 0)
		o, err := client.PaymentOrder.Get(t.Context(), f.order.ID)
		require.NoError(t, err)
		require.Equal(t, service.OrderStatusFailed, o.Status)
		require.NotNil(t, o.PaidAt)
		_, err = db.ExecContext(t.Context(), "ALTER TABLE users DROP CONSTRAINT fixture_qufu_failure")
		require.NoError(t, err)
		for range 2 {
			w := f.send(f.callback(nil))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		}
		f.assertBalance(t, 88)
	})
	t.Run("foreign_redeem_owner_never_completes", func(t *testing.T) {
		f := newFixture(t, client, db, service.OrderStatusPending, time.Now().Add(time.Hour))
		other, err := client.User.Create().SetEmail(uuid.NewString() + "@example.test").SetPasswordHash("fixture").Save(t.Context())
		require.NoError(t, err)
		_, err = client.RedeemCode.Create().SetCode(f.order.RechargeCode).SetType(service.RedeemTypeBalance).SetValue(88).SetStatus(service.StatusUsed).SetUsedBy(other.ID).SetUsedAt(time.Now()).Save(t.Context())
		require.NoError(t, err)
		require.NotEqual(t, http.StatusOK, f.send(f.callback(nil)).Code)
		f.assertBalance(t, 0)
		o, err := client.PaymentOrder.Get(t.Context(), f.order.ID)
		require.NoError(t, err)
		require.Equal(t, service.OrderStatusFailed, o.Status)
	})
}
