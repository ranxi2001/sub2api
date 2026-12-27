//go:build unit

package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLiandongSettings(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	const raw = "https://user:proxypass@proxy.test:8888"
	check := func(rec *httptest.ResponseRecorder, configured bool) map[string]any {
		t.Helper()
		require.Equal(t, 200, rec.Code)
		for _, secret := range []string{"merchant-secret", "cookie-secret", "proxypass"} {
			require.NotContains(t, rec.Body.String(), secret)
		}
		var response struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
		d := response.Data
		require.NotContains(t, d, "liandong_merchant_token")
		require.NotContains(t, d, "liandong_merchant_cookie")
		require.Equal(t, configured, d["liandong_merchant_token_configured"])
		require.Equal(t, configured, d["liandong_merchant_cookie_configured"])
		if configured {
			require.Equal(t, service.MaskProxyURL(raw), d["liandong_proxy_url"])
			require.Equal(t, float64(12), d["liandong_proxy_id"])
			require.Equal(t, "https://example.com/shop/store", d["liandong_shop_url"])
			require.True(t, d["liandong_sync_pricing"].(bool))
			require.Equal(t, true, d["liandong_enabled"])
			require.Len(t, d["liandong_goods_map"], 1)
		} else {
			require.Empty(t, d["liandong_proxy_url"])
		}
		return d
	}
	check(doUpdateSettings(t, h, map[string]any{"liandong_shop_url": " https://EXAMPLE.com/shop/store/ ", "liandong_proxy_url": raw, "liandong_proxy_id": 12, "liandong_merchant_token": "merchant-secret", "liandong_merchant_cookie": "sid=cookie-secret", "liandong_goods_map": []any{map[string]any{"goods_key": "one", "face": 20}}, "liandong_enabled": true, "liandong_sync_pricing": true}, nil), true)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	h.GetSettings(c)
	data := check(rec, true)
	check(doUpdateSettings(t, h, map[string]any{"liandong_merchant_token": "", "liandong_merchant_cookie": " ", "liandong_proxy_url": data["liandong_proxy_url"]}, nil), true)
	check(doUpdateSettings(t, h, map[string]any{"liandong_display_name": "微信"}, nil), true)
	for key, value := range map[string]any{"liandong_shop_url": "http://localhost/shop/foo", "liandong_merchant_token": "bad\nheader", "liandong_merchant_cookie": "x\rheader", "liandong_proxy_id": -1, "liandong_proxy_url": "http://proxy:70000", "liandong_display_name": strings.Repeat("微", 33), "liandong_goods_map": []any{map[string]any{"goods_key": "one", "face": -1}}} {
		bad := doUpdateSettings(t, h, map[string]any{key: value}, nil)
		require.Equal(t, 400, bad.Code, key)
	}
	require.Equal(t, raw, repo.values[service.SettingKeyLiandongProxyURL])
	require.Equal(t, "merchant-secret", repo.values[service.SettingKeyLiandongMerchantToken])
	require.Equal(t, "sid=cookie-secret", repo.values[service.SettingKeyLiandongMerchantCookie])
	check(doUpdateSettings(t, h, map[string]any{"liandong_clear_merchant_token": true, "liandong_clear_merchant_cookie": true, "liandong_proxy_url": "", "liandong_proxy_id": 0, "liandong_goods_map": []any{}}, nil), false)
	for _, key := range []string{service.SettingKeyLiandongProxyURL, service.SettingKeyLiandongMerchantToken, service.SettingKeyLiandongMerchantCookie} {
		require.Empty(t, repo.values[key])
	}
	require.Equal(t, "[]", repo.values[service.SettingKeyLiandongGoodsMap])
}

func TestLiandongSettingsOriginChange(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeyLiandongShopURL: "https://example.com/shop/first", service.SettingKeyLiandongMerchantToken: "old-token", service.SettingKeyLiandongMerchantCookie: "old-cookie"})
	rec := doUpdateSettings(t, h, map[string]any{"liandong_shop_url": "https://other.test/shop/second"}, nil)
	require.Equal(t, 200, rec.Code)
	require.Empty(t, repo.values[service.SettingKeyLiandongMerchantToken])
	require.Empty(t, repo.values[service.SettingKeyLiandongMerchantCookie])
}
