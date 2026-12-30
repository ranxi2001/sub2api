package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestQuotePriceCatalogHTTP(t *testing.T) {
	h := NewChannelHandler(nil, nil, service.NewPricingService(nil, nil))
	const body = `{"model":"sample","input":1,"output":2,"read":0,"write":1,"tariff":{"mode":"expression","timezone":"Asia/Shanghai","expression":"choose(hour < 8, base * 0.5, base)","storage_per_hour":4},"usage":{"p":1000000},"storage_token_hours":250000,"at":"2026-01-05T07:00:00+08:00"}`
	call := func(auth bool, payload string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/price-catalog/quote", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		if auth {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 19})
		}
		h.QuotePriceCatalog(c)
		return rec
	}
	require.Equal(t, http.StatusUnauthorized, call(false, body).Code)
	require.Equal(t, http.StatusBadRequest, call(true, "{").Code)
	require.Equal(t, http.StatusBadRequest, call(true, strings.Replace(body, `"p":1000000`, `"p":-1`, 1)).Code)
	rec := call(true, body)
	require.Equal(t, http.StatusOK, rec.Code)
	var response struct {
		Data service.CatalogQuote `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.Equal(t, service.CatalogQuote{Amount: 1.5, Base: 1, Storage: 1, Currency: "USD", SourceAmount: 1.5, SourceCurrency: "USD"}, response.Data)
}
