//go:build unit

package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestBinanceAdminProviderWriteResponsesUseMaskedDTO(t *testing.T) {
	dsn := os.Getenv("BINANCE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BINANCE_TEST_POSTGRES_DSN required")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("binance_admin_%d", time.Now().UnixNano())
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
	config := service.NewPaymentConfigService(client, nil, nil)
	svc := service.NewPaymentService(client, payment.NewRegistry(), payment.NewDefaultLoadBalancer(client, nil), nil, nil, config, nil, nil, nil)
	h := NewPaymentHandler(svc, config)
	router := gin.New()
	router.POST("/providers", h.CreateProvider)
	router.PUT("/providers/:id", h.UpdateProvider)
	router.GET("/providers", h.ListProviders)
	write := func(method, path, body string) map[string]any {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(res, req)
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, res.Code, res.Body.String())
		var envelope struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &envelope))
		return envelope.Data
	}
	assertSafe := func(dto map[string]any, name string) {
		keys := make([]string, 0, len(dto))
		for k := range dto {
			keys = append(keys, k)
		}
		require.ElementsMatch(t, []string{"id", "provider_key", "name", "config", "supported_types", "limits", "enabled", "refund_enabled", "allow_user_refund", "sort_order", "payment_mode", "fee_rate", "method_fee_rates"}, keys)
		require.Equal(t, name, dto["name"])
		require.Equal(t, payment.TypeBinancePay, dto["provider_key"])
		require.Equal(t, []any{payment.TypeBinancePay}, dto["supported_types"])
		require.Equal(t, "qrcode", dto["payment_mode"])
		require.Equal(t, false, dto["enabled"], "existing configured identity must remain available")
		require.Equal(t, float64(1.5), dto["fee_rate"])
		require.Equal(t, map[string]any{"receiverId": "123", "currency": "CNY", "receiveLink": "https://app.binance.com/uni-qr/fixture", "orderTimeoutMinutes": "5"}, dto["config"])
	}
	// Disabled draft: provider refresh constructs no runtime instance or request.
	created := write(http.MethodPost, "/providers", `{"provider_key":"binance_pay","name":"fixture","enabled":false,"supported_types":["binance_pay"],"payment_mode":"qrcode","fee_rate":1.5,"config":{"apiKey":"fictional-api-secret","secretKey":"fictional-signing-secret","receiverId":"123","currency":"CNY","receiveLink":"https://app.binance.com/uni-qr/fixture","orderTimeoutMinutes":"5"}}`)
	assertSafe(created, "fixture")
	id := int64(created["id"].(float64))
	path := "/providers/" + strconv.FormatInt(id, 10)
	assertSafe(write(http.MethodPut, path, `{"name":"renamed"}`), "renamed")
	assertSafe(write(http.MethodPut, path, `{"config":{"apiKey":"","secretKey":""}}`), "renamed")
	stored, err := client.PaymentProviderInstance.Get(context.Background(), id)
	require.NoError(t, err)
	var saved map[string]string
	require.NoError(t, json.Unmarshal([]byte(stored.Config), &saved))
	require.Equal(t, "fictional-api-secret", saved["apiKey"])
	require.Equal(t, "fictional-signing-secret", saved["secretKey"])
	require.Equal(t, "5", saved["orderTimeoutMinutes"])
	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/providers", nil))
	require.Equal(t, http.StatusOK, res.Code)
	var listed struct {
		Data []map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &listed))
	require.Len(t, listed.Data, 1)
	assertSafe(listed.Data[0], "renamed")
}
