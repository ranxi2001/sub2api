//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func catfkFixtureResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestCatfkCheckoutQR(t *testing.T) {
	const cashier = "https://excashier.alipay.com/standard/auth.htm?payOrderId=sample"
	const qr = "https://qr.alipay.com/sample"
	const checkout = "https://catfk.com/payApi/AlipayPc/pay.html?trade_no=sample"
	const form = `<form method="POST" id="alipaysubmit" action="https://openapi.alipay.com/gateway.do?charset=utf-8"><input type="hidden" name="method" value="alipay.trade.page.pay"><input type="hidden" name="biz_content" value='{&quot;out_trade_no&quot;:&quot;sample&quot;,&quot;total_amount&quot;:&quot;10.10&quot;}'><input type="hidden" name="sign" value="a+b/c="></form>`
	for _, tc := range []struct {
		name, link, form, destination, code string
		wantRequests                        int
		want                                string
	}{
		{"signed checkout", checkout, form, cashier, qr, 3, qr},
		{"different order link", checkout + "2", form, cashier, qr, 0, ""},
		{"other payment provider", "https://pay.example.org/", form, cashier, qr, 0, ""},
		{"other form order", checkout, strings.Replace(form, "sample", "other", 1), cashier, qr, 1, ""},
		{"different total", checkout, strings.Replace(form, "10.10", "10.18", 1), cashier, qr, 1, ""},
		{"different API method", checkout, strings.Replace(form, "alipay.trade.page.pay", "other", 1), cashier, qr, 1, ""},
		{"unexpected form recipient", checkout, strings.Replace(form, "openapi.alipay.com", "example.org", 1), cashier, qr, 1, ""},
		{"unexpected redirect", checkout, form, "https://example.org/cashier", qr, 2, ""},
		{"unexpected QR host", checkout, form, cashier, "https://qr.alipay.com.example.org/sample", 3, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewCatfkService(nil, nil)
			calls := 0
			svc.client.Transport = catfkTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				switch req.URL.Host {
				case "catfk.com":
					return catfkFixtureResponse(200, tc.form), nil
				case "openapi.alipay.com":
					require.Equal(t, http.MethodPost, req.Method)
					require.Equal(t, "https://catfk.com/", req.Referer())
					require.Equal(t, "a+b/c=", req.PostFormValue("sign"))
					r := catfkFixtureResponse(http.StatusFound, "")
					r.Header.Set("Location", tc.destination)
					return r, nil
				case "excashier.alipay.com":
					require.Equal(t, http.MethodGet, req.Method)
					return catfkFixtureResponse(200, fmt.Sprintf(`<input name="qrCode" id="J_qrCode" type="hidden" value="%s">`, tc.code)), nil
				default:
					t.Fatalf("unexpected checkout host %s", req.URL.Host)
					return nil, nil
				}
			})
			payment := &CatfkPayment{TradeNo: "sample", PayURL: tc.link, Total: "10.1"}
			require.Equal(t, tc.want, svc.alipayCheckoutQR(t.Context(), payment))
			require.Equal(t, tc.wantRequests, calls)
		})
	}
}

func TestCatfkSlowCashierRestoresAmountAndQR(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := NewCatfkService(nil, nil)
		payment := &CatfkPayment{TradeNo: "sample", PayURL: "https://catfk.com/payApi/AlipayPc/pay.html?trade_no=sample"}
		svc.client.Transport = catfkTransport(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodGet {
				return catfkFixtureResponse(200, `<form method="post" id="alipaysubmit" action="https://openapi.alipay.com/gateway.do"><input type="hidden" name="method" value="alipay.trade.page.pay"><input type="hidden" name="biz_content" value='{"out_trade_no":"sample","total_amount":"10.18"}'><input type="hidden" name="sign" value="fixture"></form>`), nil
			}
			select {
			case <-time.After(7 * time.Second):
				return catfkFixtureResponse(200, `<input name="qrCode" id="J_qrCode" value="https://qr.alipay.com/fixture">`), nil
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		})
		require.Equal(t, "https://qr.alipay.com/fixture", svc.alipayCheckoutQR(t.Context(), payment))
		require.Equal(t, "10.18", payment.Total.String())
	})
}

func TestCatfkSharedCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		settings := &paymentConfigSettingRepoStub{values: map[string]string{SettingKeyCatfkEnabled: "true", SettingKeyCatfkShopURL: "https://catfk.com/shop/one"}}
		svc := NewCatfkService(&SettingService{settingRepo: settings}, nil)
		var requests atomic.Int32
		release := make(chan struct{})
		svc.client.Transport = catfkTransport(func(req *http.Request) (*http.Response, error) {
			n := requests.Add(1)
			<-release
			if n == 2 {
				return catfkFixtureResponse(http.StatusBadGateway, ""), nil
			}
			return catfkFixtureResponse(200, fmt.Sprintf(`{"code":1,"data":{"list":[{"goods_key":"key","price":1,"extend":{"stock_count":%d}}]}}`, n)), nil
		})
		first, cancel := context.WithCancel(ctx)
		defer cancel()
		errs := make(chan error, 1)
		go func() { _, err := svc.Products(first); errs <- err }()
		synctest.Wait()
		other := make(chan []CatfkProduct, 1)
		go func() { items, _ := svc.Products(ctx); other <- items }()
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-errs, context.Canceled)
		close(release)
		require.Len(t, <-other, 1)
		items, err := svc.Products(ctx)
		require.NoError(t, err)
		require.Equal(t, 1, items[0].Stock)
		require.EqualValues(t, 1, requests.Load())
		time.Sleep(time.Minute + time.Second)
		_, err = svc.Products(ctx)
		require.Error(t, err)
		items, err = svc.Products(ctx)
		require.NoError(t, err)
		require.Equal(t, 3, items[0].Stock)
		settings.values[SettingKeyCatfkShopURL] = "https://catfk.com/shop/two"
		items, err = svc.Products(ctx)
		require.NoError(t, err)
		require.Equal(t, 4, items[0].Stock)
		settings.values[SettingKeyCatfkEnabled] = "false"
		_, err = svc.Products(ctx)
		require.Error(t, err)
		require.EqualValues(t, 4, requests.Load())
	})
}
