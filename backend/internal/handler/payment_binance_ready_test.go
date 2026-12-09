//go:build unit

package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/bepusdt"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"github.com/v03413/bepusdt/app/model"
)

type binanceReadySettings struct{ service.SettingRepository }

func (binanceReadySettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{service.SettingPaymentEnabled: "true"}, nil
}

func (binanceReadySettings) GetValue(context.Context, string) (string, error) {
	return "", service.ErrSettingNotFound
}

type binanceReadyUsers struct {
	service.UserRepository
	user *service.User
}

func (r binanceReadyUsers) GetByID(context.Context, int64) (*service.User, error) { return r.user, nil }

type binanceReadyTransport func(*http.Request) (*http.Response, error)

func (f binanceReadyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func binanceReadyPostgres(t *testing.T) *dbent.Client {
	t.Helper()
	dsn := os.Getenv("BINANCE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BINANCE_TEST_POSTGRES_DSN required")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("binance_ready_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE"); _ = admin.Close() })
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(context.Background()))
	raw, err := migrations.FS.ReadFile("410_binance_uid_payment.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(raw))
	require.NoError(t, err)
	return client
}

// The real create service commits the order, then the real Binance provider
// pauses at account validation. HTTP get/list must not disclose instructions.
// The transport supplies only fictional account responses, never real payments.
func TestBinancePostgresCustomerInstructionsWaitForAccountValidation(t *testing.T) {
	for _, validAccount := range []bool{false, true} {
		t.Run(strconv.FormatBool(validAccount), func(t *testing.T) {
			client := binanceReadyPostgres(t)
			cleanup, err := bepusdt.InitializeForTest(t.TempDir())
			require.NoError(t, err)
			t.Cleanup(cleanup)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "6.6"}))
			config := service.NewPaymentConfigService(client, binanceReadySettings{}, nil)
			_, err = config.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{ProviderKey: payment.TypeBinancePay, Name: "fixture", Enabled: true, SupportedTypes: []string{payment.TypeBinancePay}, Config: map[string]string{"apiKey": "fictional-key", "secretKey": "fictional-secret", "receiverId": "123", "currency": "CNY", "receiveLink": "https://app.binance.com/uni-qr/fixture"}})
			require.NoError(t, err)
			user, err := client.User.Create().SetEmail("ready@example.invalid").SetPasswordHash("fixture").Save(ctx)
			require.NoError(t, err)
			svc := service.NewPaymentService(client, payment.NewRegistry(), payment.NewDefaultLoadBalancer(client, nil), nil, nil, config, binanceReadyUsers{user: &service.User{ID: user.ID, Email: user.Email, Status: service.StatusActive}}, nil, nil)
			h := NewPaymentHandler(svc, config)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID})
			})
			router.POST("/orders", h.CreateOrder)
			router.GET("/orders/my", h.GetMyOrders)
			router.GET("/orders/:id", h.GetOrder)
			entered, release := make(chan struct{}), make(chan struct{})
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			previous := http.DefaultTransport
			http.DefaultTransport = binanceReadyTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api.binance.com" {
					return nil, fmt.Errorf("unexpected fixture host")
				}
				body := ""
				switch r.URL.Path {
				case "/api/v3/time":
					body = `{"serverTime":1800000000000}`
				case "/sapi/v1/account/apiRestrictions":
					body = `{"enableReading":true}`
				case "/api/v3/account":
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
					body = `{"uid":456}`
					if validAccount {
						body = `{"uid":123}`
					}
				default:
					return nil, fmt.Errorf("unexpected fixture path")
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			created := make(chan *httptest.ResponseRecorder, 1)
			finished := make(chan struct{})
			defer func() {
				cancel()
				select {
				case <-release:
				default:
					close(release)
				}
				<-finished
				http.DefaultTransport = previous
			}()
			go func() {
				defer close(finished)
				res := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(`{"amount":66,"payment_type":"binance_pay","order_type":"balance"}`)).WithContext(ctx)
				req.Header.Set("Content-Type", "application/json")
				router.ServeHTTP(res, req)
				created <- res
			}()
			select {
			case <-entered:
			case res := <-created:
				t.Fatalf("create ended before validation: %s", res.Body)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			order, err := client.PaymentOrder.Query().Only(ctx)
			require.NoError(t, err)
			frozen, err := json.Marshal(order.ProviderSnapshot)
			require.NoError(t, err)
			read := func(ready bool) {
				for _, path := range []string{"/orders/" + strconv.FormatInt(order.ID, 10), "/orders/my"} {
					res := httptest.NewRecorder()
					router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx))
					require.Equal(t, http.StatusOK, res.Code)
					var envelope struct {
						Data json.RawMessage `json:"data"`
					}
					require.NoError(t, json.Unmarshal(res.Body.Bytes(), &envelope))
					var dto map[string]any
					if path == "/orders/my" {
						var page struct {
							Items []map[string]any `json:"items"`
						}
						require.NoError(t, json.Unmarshal(envelope.Data, &page))
						require.Len(t, page.Items, 1)
						dto = page.Items[0]
					} else {
						require.NoError(t, json.Unmarshal(envelope.Data, &dto))
					}
					if ready {
						details := dto["binance_pay"].(map[string]any)
						require.Equal(t, "123", details["receiver_id"])
						require.Equal(t, "10.00", details["exact_amount"])
						require.NotEmpty(t, details["reference"])
						require.Equal(t, "https://app.binance.com/uni-qr/fixture", details["receive_link"])
					} else {
						require.NotContains(t, dto, "binance_pay")
					}
					for _, key := range []string{"provider_snapshot", "qr_code", "pay_url"} {
						require.NotContains(t, dto, key)
					}
				}
			}
			read(false)
			close(release)
			var res *httptest.ResponseRecorder
			select {
			case res = <-created:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if validAccount {
				require.Equal(t, http.StatusOK, res.Code)
			} else {
				require.GreaterOrEqual(t, res.Code, 400)
			}
			read(validAccount)
			reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			after, err := json.Marshal(reloaded.ProviderSnapshot)
			require.NoError(t, err)
			require.JSONEq(t, string(frozen), string(after), "validation must not change the quote or reference")
			if validAccount {
				for _, status := range []string{service.OrderStatusExpired, service.OrderStatusCancelled} {
					_, err = client.PaymentOrder.UpdateOneID(order.ID).SetStatus(status).Save(ctx)
					require.NoError(t, err)
					read(true)
				}
			} else {
				require.Equal(t, service.OrderStatusFailed, reloaded.Status)
				require.Nil(t, reloaded.PayURL)
			}
		})
	}
}
