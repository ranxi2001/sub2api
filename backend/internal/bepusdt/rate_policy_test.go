//go:build unit

package bepusdt

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"github.com/v03413/bepusdt/app/model"
)

type rateRoundTrip func(*http.Request) (*http.Response, error)

func (f rateRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBEpusdtRatePolicyLockSurvivesSyncRestartAndKeepsOrderRate(t *testing.T) {
	dir := t.TempDir()
	cleanup, err := InitializeForTest(dir)
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, SaveWallet(ctx, model.Wallet{Address: "0x1111111111111111111111111111111111111111", TradeType: "usdt.bep20", Status: 1}))
	require.NoError(t, SaveRate(ctx, "CNY", "USDT", "6.65"))
	req := CreateRequest{OrderID: "before-lock", Amount: "66.50", TradeType: "usdt.bep20", Currency: "CNY", ExpiresAt: time.Now().Add(time.Minute * 5)}
	before, err := Create(ctx, req)
	require.NoError(t, err)
	require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "6.62", Adjustment: "-0.05"}))
	require.NoError(t, SaveRate(ctx, "CNY", "USDT", "7.5")) // Later ordinary/manual quote cannot break the lock.
	n, err := model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "6.62", n.String())
	req.OrderID = "after-lock"
	req.Amount = "66.20"
	after, err := Create(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "6.62", after.Rate)
	saved, err := Order(ctx, before.TradeId)
	require.NoError(t, err)
	require.Equal(t, before.Rate, saved.Rate)
	old := http.DefaultTransport
	http.DefaultTransport = rateRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tether":{"cny":6.9}}`)), Header: make(http.Header)}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = old })
	require.NoError(t, model.SyncRateSources(ctx, true))
	n, err = model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "6.62", n.String())
	cleanup()
	cleanup, err = InitializeForTest(dir)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	n, err = model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "6.62", n.String())
	views, err := model.RatePolicyViews(ctx)
	require.NoError(t, err)
	require.Equal(t, "manual", views[0].Source)
	require.Equal(t, "0", views[0].Adjustment)
	require.Equal(t, "6.62", views[0].EffectiveRate)
}

func TestBEpusdtRatePolicyBinanceChannelAdjustmentAndFailure(t *testing.T) {
	cleanup, err := InitializeForTest(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(cleanup)
	ctx := context.Background()
	require.NoError(t, SaveRate(ctx, "CNY", "USDT", "7.2"))
	p := model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "binance_c2c", TradeType: "SELL", Adjustment: "-0.05"}
	require.NoError(t, model.SaveRatePolicy(ctx, p))
	_, err = model.GetOrderRate("USDT", "CNY", "")
	require.ErrorContains(t, err, "no quote")
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	response := `{"code":"000000","success":true,"data":{"asset":"USDT","fiat":"CNY","price":"6.65"}}`
	status := 200
	binanceCalls := 0
	http.DefaultTransport = rateRoundTrip(func(r *http.Request) (*http.Response, error) {
		body := `{"tether":{"cny":7.3}}`
		code := 200
		if r.URL.Host == "www.binance.com" {
			binanceCalls++
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "/bapi/c2c/v1/public/c2c/agent/quote-price", r.URL.Path)
			require.Equal(t, p.TradeType, r.URL.Query().Get("tradeType"))
			require.Equal(t, "USDT", r.URL.Query().Get("asset"))
			require.Equal(t, "CNY", r.URL.Query().Get("fiat"))
			require.Empty(t, r.Header.Get("Authorization"))
			body = response
			code = status
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	require.NoError(t, model.SyncRateSources(ctx, true))
	require.Equal(t, 1, binanceCalls)
	n, err := model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.True(t, decimal.RequireFromString("6.60").Equal(n))
	views, err := model.RatePolicyViews(ctx)
	require.NoError(t, err)
	require.Equal(t, "6.65", views[0].BaseRate)
	require.Equal(t, "6.6", views[0].EffectiveRate)
	p.Adjustment = "+0.03"
	require.NoError(t, model.SaveRatePolicy(ctx, p))
	n, err = model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "6.68", n.String())
	// A market move below the adjustment blocks orders instead of retaining
	// an older usable quote. The raw quotation still remains visible.
	p.Adjustment = "-6"
	require.NoError(t, model.SaveRatePolicy(ctx, p))
	response = `{"code":"000000","data":{"asset":"USDT","fiat":"CNY","price":5}}`
	require.Error(t, model.SyncRateSources(ctx, true))
	_, err = model.GetOrderRate("USDT", "CNY", "")
	require.Error(t, err)
	p.Adjustment = "+0.03"
	require.NoError(t, model.SaveRatePolicy(ctx, p))
	response = `{"code":"000000","data":{"asset":"USDT","fiat":"CNY","price":6.65}}`
	require.NoError(t, model.SyncRateSources(ctx, true))
	p.Adjustment = "-6.65"
	require.Error(t, model.SaveRatePolicy(ctx, p))
	p.Adjustment = "0"
	for _, invalid := range []string{`{}`, `{"code":"error","data":{"asset":"USDT","fiat":"CNY","price":"9"}}`, `{"code":"000000","success":false,"data":{"asset":"USDT","fiat":"CNY","price":"9"}}`, `{"code":"000000","data":{"asset":"USDT","fiat":"CNY","price":"0"}}`, `{"code":"000000","data":{"asset":"USDT","fiat":"CNY","price":"NaN"}}`, `{"code":"000000","data":{"asset":"USDT","fiat":"CNY","price":"1e999999"}}`} {
		response = invalid
		require.Error(t, model.SyncRateSources(ctx, true))
		n, err = model.GetOrderRate("USDT", "CNY", "")
		require.NoError(t, err)
		require.Equal(t, "6.68", n.String(), "failure keeps the previous source quote")
	}
	status = 429
	require.ErrorContains(t, model.SyncRateSources(ctx, true), "429")
	p.TradeType = "BUY"
	require.NoError(t, model.SaveRatePolicy(ctx, p))
	_, err = model.GetOrderRate("USDT", "CNY", "")
	require.ErrorContains(t, err, "no quote", "must not reuse SELL or CoinGecko for BUY")
	status = 200
	response = `{"code":"000000","success":true,"data":{"asset":"USDT","fiat":"CNY","price":"6.7"}}`
	require.NoError(t, model.SyncRateSources(ctx, true))
	n, err = model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "6.7", n.String())
	require.NoError(t, model.Db.Model(&model.Rate{}).Where("source = ?", "binance_c2c:BUY").Update("created_at", time.Now().Add(-4*time.Hour)).Error)
	_, err = model.GetOrderRate("USDT", "CNY", "")
	require.ErrorContains(t, err, "stale")
	p.Source = "coingecko"
	p.Adjustment = "-0.05"
	require.NoError(t, model.SaveRatePolicy(ctx, p))
	n, err = model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "7.25", n.String())
}

func TestBEpusdtRatePolicyRejectsInvalidConfigAndPreservesLegacy(t *testing.T) {
	cleanup, err := InitializeForTest(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(cleanup)
	ctx := context.Background()
	require.NoError(t, SaveRate(ctx, "CNY", "USDT", "6.65"))
	n, err := model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "6.65", n.String())
	for _, p := range []model.RatePolicy{
		{Crypto: "BAD", Fiat: "CNY", Source: "manual", FixedRate: "1"},
		{Crypto: "USDT", Fiat: "BAD", Source: "manual", FixedRate: "1"},
		{Crypto: "USDT", Fiat: "CNY", Source: "unknown"},
		{Crypto: "USDT", Fiat: "CNY", Source: "binance_c2c", TradeType: "HOLD"},
		{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "0"},
		{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "-1"},
		{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "NaN"},
		{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "1e999999"},
		{Crypto: "USDT", Fiat: "CNY", Source: "coingecko", Adjustment: "-6.66"},
	} {
		require.Error(t, model.SaveRatePolicy(ctx, p))
	}
	n, err = model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "6.65", n.String())
}

func TestBEpusdtRatePolicyC2CDual(t *testing.T) {
	cleanup, err := InitializeForTest(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(cleanup)
	ctx := context.Background()
	require.NoError(t, SaveRate(ctx, "CNY", "USDT", "7.1"))
	p := model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: model.RateSourceC2CDual, TradeType: "SELL", Adjustment: "-0.05", FixedRate: "99"}
	require.Error(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: model.RateSourceC2CDual, TradeType: "HOLD"}))
	require.NoError(t, model.SaveRatePolicy(ctx, p))
	saved, configured, err := model.LoadRatePolicy(ctx, "USDT", "CNY")
	require.NoError(t, err)
	require.True(t, configured)
	require.Empty(t, saved.FixedRate)

	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	mode := "success"
	http.DefaultTransport = rateRoundTrip(func(r *http.Request) (*http.Response, error) {
		status := http.StatusOK
		body := ""
		switch r.URL.Host {
		case "api.coingecko.com":
			body = `{"tether":{"cny":7.3}}`
		case "www.okx.com":
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "cny", r.URL.Query().Get("quoteCurrency"))
			require.Equal(t, "usdt", r.URL.Query().Get("baseCurrency"))
			if mode == "okx-fail" || mode == "both-fail" {
				status = http.StatusInternalServerError
			}
			body = `{"code":"0","data":{"buy":[{"price":"7.30"},{"price":"7.28"},{"price":"7.25"},{"price":"7.20"},{"price":"7.10"},{"price":"7.00"}],"sell":[]}}`
		case "p2p.binance.com":
			require.Equal(t, http.MethodPost, r.Method)
			if mode == "binance-fail" || mode == "both-fail" {
				status = http.StatusInternalServerError
			}
			body = `{"success":true,"code":"000000","data":[{"adv":{"price":"7.26","isTradable":true}},{"adv":{"price":"7.24","isTradable":true}},{"adv":{"price":"7.22","isTradable":true}},{"adv":{"price":"7.18","isTradable":true}}]}`
		default:
			return nil, errors.New("unexpected request host: " + r.URL.Host)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	require.NoError(t, model.SyncRateSources(ctx, true))
	n, err := model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "7.1867", n.String())

	mode = "okx-fail"
	require.NoError(t, model.SyncRateSources(ctx, true))
	n, err = model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "7.18", n.String())

	mode = "binance-fail"
	require.NoError(t, model.SyncRateSources(ctx, true))
	n, err = model.GetOrderRate("USDT", "CNY", "")
	require.NoError(t, err)
	require.Equal(t, "7.1933", n.String())

	mode = "both-fail"
	var before int64
	require.NoError(t, model.Db.Model(&model.Rate{}).Where("source = ?", "c2c_dual:SELL").Count(&before).Error)
	require.Error(t, model.SyncRateSources(ctx, true))
	var after int64
	require.NoError(t, model.Db.Model(&model.Rate{}).Where("source = ?", "c2c_dual:SELL").Count(&after).Error)
	require.Equal(t, before, after)
	require.NoError(t, model.Db.Where("source = ?", "c2c_dual:SELL").Delete(&model.Rate{}).Error)
	_, err = model.GetOrderRate("USDT", "CNY", "")
	require.ErrorContains(t, err, "no quote")
}
