//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLiandongConfiguration(t *testing.T) {
	canonical, origin, token, category, err := ParseLiandongShopURL(" https://EXAMPLE.com:443/shop/one/cat-2/ ")
	require.NoError(t, err)
	require.Equal(t, []string{"https://example.com/shop/one/cat-2", "https://example.com", "one", "cat-2"}, []string{canonical, origin, token, category})
	for _, raw := range []string{"", "http://example.com/shop/x", "https://localhost./shop/x", "https://127.0.0.1/shop/x", "https://[::1]/shop/x", "https://10.0.0.1/shop/x", "https://u@example.com/shop/x", "https://example.com:80/shop/x", canonical + "?", canonical + "#bad", canonical + "/extra", origin + "/shop/a%2fb", origin + "/shop/.."} {
		require.False(t, ValidLiandongShopURL(raw), raw)
	}
	for _, scheme := range []string{"http", "https", "socks5", "socks5h"} {
		got, e := ValidateLiandongProxyURL(scheme + "://test:private@proxy.test:8080")
		require.NoError(t, e)
		require.NotContains(t, MaskProxyURL(got), "private")
		require.True(t, IsMaskedProxyURL(MaskProxyURL(got)))
	}
	for _, raw := range []string{"file:///tmp", "ftp://proxy", "http://:8080", "http://host:0", "http://host:65536", "http://host/path", "http://host?", "http://host#frag", "http://host:80 x", "http://u:private@host:bad"} {
		_, e := ValidateLiandongProxyURL(raw)
		require.Error(t, e, raw)
		require.NotContains(t, e.Error(), "private")
	}
	normalized, e := NormalizeLiandongGoodsMap([]LiandongGoodsMapping{{" b ", 20}, {}, {"a", 10}})
	require.NoError(t, e)
	require.Equal(t, []LiandongGoodsMapping{{"a", 10}, {"b", 20}}, normalized)
	for _, items := range [][]LiandongGoodsMapping{{{"a", 0}}, {{"a", 100001}}, {{"a/b", 1}}, {{"a", 1}, {"a", 2}}, {{"a", 1}, {"b", 1}}, make([]LiandongGoodsMapping, 33)} {
		_, e = NormalizeLiandongGoodsMap(items)
		require.Error(t, e)
	}
	cfg := LiandongDirectConfig{MerchantToken: "token1", MerchantCookie: "cookie1", ProxyURL: "http://u:secret1@proxy"}
	sig := liandongConfigSignature(cfg, "")
	require.Len(t, sig, 64)
	for _, field := range []*string{&cfg.MerchantToken, &cfg.MerchantCookie, &cfg.ProxyURL} {
		old := *field
		*field = strings.Replace(old, "1", "2", 1)
		require.NotEqual(t, sig, liandongConfigSignature(cfg, ""))
		*field = old
	}
	require.NotEqual(t, sig, liandongConfigSignature(cfg, "pool"))
}

type ldProxyRepo struct {
	ProxyRepository
	p *Proxy
}

func (r ldProxyRepo) GetByID(context.Context, int64) (*Proxy, error) { return r.p, nil }
func TestLiandongProxySelection(t *testing.T) {
	ctx := t.Context()
	s := NewCatfkService(nil, nil)
	cfg := LiandongDirectConfig{}
	info, err := s.resolveLiandongProxy(ctx, cfg)
	require.NoError(t, err)
	require.Equal(t, "direct", info.Mode)
	cfg.ProxyID = 9
	cfg.ProxyURL = "http://alternate.test:8080"
	past := time.Now().Add(-time.Minute)
	for _, p := range []*Proxy{nil, {Status: "inactive"}, {Status: StatusActive, ExpiresAt: &past}, {Status: StatusActive, Protocol: "http", Host: "proxy", Port: 0}} {
		s.SetProxyRepository(ldProxyRepo{p: p})
		_, info, err := s.newLiandongClient(ctx, cfg)
		require.ErrorIs(t, err, errLDProxyUnavailable)
		require.Equal(t, "pool", info.Mode)
		require.Empty(t, info.URL)
	}
	s.SetProxyRepository(ldProxyRepo{p: &Proxy{ID: 9, Status: StatusActive, Protocol: "http", Host: "pool.test", Port: 9000, Username: "user", Password: "private"}})
	info, err = s.resolveLiandongProxy(ctx, cfg)
	require.NoError(t, err)
	require.Equal(t, "http://user:private@pool.test:9000", info.URL)
	require.NotContains(t, info.Summary, "private")
}

const ldQR = "weixin://wxpay/bizpayurl?pr=abcd_123"
const ldTarget = "/payApi/WeixinNative/pay.html?trade_no=trade"

type ldStore struct {
	merchantCalls                                              []string
	t                                                          *testing.T
	mu                                                         sync.Mutex
	mode, contact, batch                                       string
	total, orders, discount, params, updates, queries, details int
	paid                                                       bool
}

func (m *ldStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.t
	var body map[string]any
	if r.Method == "POST" {
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
	}
	if strings.HasPrefix(r.URL.Path, "/merchantApi/") {
		m.merchantCalls = append(m.merchantCalls, r.URL.Path)
		assert.NotEmpty(t, r.Header.Get("Merchant-Token"))
		assert.NotEmpty(t, r.Header.Get("Cookie"))
	} else {
		assert.Empty(t, r.Header.Get("Merchant-Token"))
		assert.Empty(t, r.Header.Get("Cookie"))
	}
	var data any
	code := 1
	switch r.URL.Path {
	case "/merchantApi/user/userinfo":
		switch m.mode {
		case "401":
			w.WriteHeader(401)
			return
		case "expired":
			code = 401
		case "challenge":
			fmt.Fprint(w, "<html>captcha</html>")
			return
		case "error":
			fmt.Fprint(w, `{"code":2,"msg":"secret-token"}`)
			return
		}
		data = map[string]any{"username": "merchant", "params": map[string]int{"default_fee_payer": 1}}
	case "/shopApi/Shop/getUserChannel":
		data = []map[string]any{{"id": 37, "code": "WeixinNative", "status": 1, "rate": 2}}
	case "/shopApi/Shop/goodsList":
		data = json.RawMessage(`{"list":[{"goods_key":"key","name":"10 USD","price":10,"extend":{"stock_count":4,"limit_count":1}}]}`)
	case "/shopApi/Shop/getGoodsPrice":
		assert.Equal(t, float64(37), body["channel_id"])
		data = json.RawMessage(`{"original_amount":10,"total_amount":10,"fee_payer":0}`)
		if body["coupon_code"] == "coupon-1" {
			data = json.RawMessage(`{"original_amount":10,"total_amount":8,"fee_payer":0,"coupon_available":1,"coupon_price":2}`)
		}
	case "/merchantApi/SalesCoupon/list":
		data = json.RawMessage(`{"list":[]}`)
		if m.batch != "" && body["name"] == m.batch {
			data = map[string]any{"list": []any{map[string]any{"id": 5, "name": m.batch}}}
		}
	case "/merchantApi/SalesCoupon/update":
		assert.Equal(t, float64(2), body["amount"])
		assert.Equal(t, float64(10), body["discount_limit"])
		assert.Equal(t, float64(1), body["count"])
		m.batch, _ = body["name"].(string)
	case "/merchantApi/SalesCoupon/codeList":
		assert.Equal(t, float64(5), body["coupon_id"])
		data = json.RawMessage(`{"list":[{"code":"coupon-1","status":0}]}`)
	case "/shopApi/Pay/order":
		assert.Equal(t, float64(37), body["channel_id"])
		assert.Equal(t, "key", body["goods_key"])
		assert.NotEmpty(t, r.Header.Get("Visitorid"))
		m.orders++
		m.contact, _ = body["contact"].(string)
		assert.NotEmpty(t, m.contact)
		if body["coupon_code"] == "coupon-1" {
			m.discount = 2
		}
		m.total = 10 - m.discount
		if m.mode == "lost" {
			w.WriteHeader(502)
			return
		}
		data = map[string]any{"trade_no": "trade", "total_amount": m.total}
	case "/shopApi/Pay/payment":
		assert.Equal(t, "trade", r.URL.Query().Get("trade_no"))
		http.Redirect(w, r, ldTarget, 302)
		return
	case "/payApi/WeixinNative/pay.html":
		assert.Equal(t, ldTarget, r.RequestURI)
		fmt.Fprintf(w, `订单号：trade <div data-clipboard-text="trade"><div class="price"><span>%d.00</span></div><div class="pay_type"><span>微信</span></div><img class="code" src="/payApi/common/generateQrcode.html?str=%s">`, m.total, url.QueryEscape(ldQR))
		return
	case "/shopApi/Pay/query":
		m.queries++
		if !m.paid {
			code = 0
		}
	case "/merchantApi/order/list", "/merchantApi/Order/orderInfo":
		if r.URL.Path == "/merchantApi/order/list" && body["contact"] == "LD_PROBE_NONEXISTENT_0000" {
			assert.Equal(t, map[string]any{
				"current": 1.0, "pageSize": 1.0, "status": 999.0, "trade_no": "",
				"contact": "LD_PROBE_NONEXISTENT_0000", "card_no": "", "start_time": 0.0, "end_time": 0.0,
			}, body)
			switch m.mode {
			case "list_expired":
				code = 401
			case "list_challenge":
				fmt.Fprint(w, "<html>captcha</html>")
				return
			case "list_missing":
				data = json.RawMessage(`{}`)
			case "list_null":
				data = json.RawMessage(`{"list":null}`)
			case "list_invalid":
				data = json.RawMessage(`{"list":{}}`)
			default:
				data = json.RawMessage(`{"list":[]}`)
			}
			break
		}
		status := 0
		if m.paid {
			status = 1
		}
		if m.mode == "refund" {
			status = 3
		}
		amount := m.total
		if m.mode == "amount" {
			amount++
		}
		row := map[string]any{"trade_no": "trade", "status": status, "contact": m.contact, "total_amount": amount, "quantity": 1, "goods": map[string]string{"goods_key": "key", "goods_type": "card"}, "response": map[string]any{"cards": []string{"test-card"}}, "sendout": 1}
		if m.discount > 0 {
			row["use_coupon"] = 1
			row["coupon_price"] = 2
			row["coupon_code"] = "coupon-1"
		}
		if r.URL.Path == "/merchantApi/order/list" {
			assert.Equal(t, m.contact, body["contact"])
			if m.mode == "lost" {
				assert.Empty(t, body["trade_no"])
			}
			data = map[string]any{"total": 1, "list": []any{row}}
		} else {
			m.details++
			assert.Equal(t, "trade", body["trade_no"])
			data = row
		}
	case "/merchantApi/shop/updateParams":
		assert.Equal(t, float64(0), body["params"].(map[string]any)["default_fee_payer"])
		m.params++
	case "/merchantApi/Goods/list":
		data = json.RawMessage(`{"list":[{"id":8,"goods_key":"key"},{"id":9,"goods_key":"unmapped"}]}`)
	case "/merchantApi/Goods/info":
		assert.Equal(t, float64(8), body["id"])
		data = json.RawMessage(`{"id":8,"price":12,"name":"keep","fee_payer":1}`)
	case "/merchantApi/Goods/update":
		assert.Equal(t, float64(10), body["price"])
		assert.Equal(t, "keep", body["name"])
		assert.Equal(t, float64(0), body["fee_payer"])
		m.updates++
	default:
		t.Errorf("unexpected request %s", r.URL.Path)
		w.WriteHeader(404)
		return
	}
	assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"code": code, "data": data}))
}

// Exercise the normal HTTP proxy configuration. CONNECT is pinned to the local TLS fixture.
func newLDStore(t *testing.T, mode string) (*CatfkService, *ldStore) {
	m := &ldStore{t: t, mode: mode}
	shop := httptest.NewTLSServer(m)
	t.Cleanup(shop.Close)
	var connects atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "example.com:443" {
			t.Errorf("unexpected proxy target %s", r.Host)
			w.WriteHeader(400)
			return
		}
		connects.Add(1)
		if mode == "proxy" {
			w.WriteHeader(502)
			return
		}
		dst, err := net.Dial("tcp", shop.Listener.Addr().String())
		if err != nil {
			t.Error(err)
			return
		}
		defer dst.Close()
		src, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer src.Close()
		fmt.Fprint(src, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() { _, _ = io.Copy(dst, buf); dst.Close() }()
		_, _ = io.Copy(src, dst)
	}))
	t.Cleanup(proxy.Close)
	t.Cleanup(func() { assert.Positive(t, connects.Load()) })
	repo := &paymentConfigSettingRepoStub{values: map[string]string{SettingKeyLiandongEnabled: "true", SettingPaymentEnabled: "true", SettingKeyLiandongShopURL: "https://example.com/shop/store", SettingKeyLiandongMerchantToken: "secret-token", SettingKeyLiandongMerchantCookie: "sid=private", SettingKeyLiandongProxyURL: proxy.URL, SettingKeyLiandongGoodsMap: `[{"goods_key":"key","face":10}]`}}
	s := NewCatfkService(&SettingService{settingRepo: repo}, nil)
	s.ldClientFactory = func(raw string) (*http.Client, error) {
		if raw != proxy.URL {
			return nil, errLDProxyUnavailable
		}
		c, e := defaultLiandongHTTPClient(raw)
		if e != nil {
			return nil, e
		}
		if mode == "proxy" {
			return c, nil
		}
		_, proxyAddr, e := proxyurl.Parse(raw)
		if e != nil {
			return nil, e
		}
		tr := &http.Transport{}
		if e := proxyutil.ConfigureTransportProxy(tr, proxyAddr); e != nil {
			return nil, e
		}
		tr.TLSClientConfig = shop.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != proxy.Listener.Addr().String() {
				return nil, fmt.Errorf("non-local dial refused")
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
		c.Transport = tr
		t.Cleanup(tr.CloseIdleConnections)
		return c, nil
	}
	return s, m
}
func TestLiandongProbe(t *testing.T) {
	for mode, want := range map[string]string{"ok": "ready", "401": "auth_expired", "expired": "auth_expired", "challenge": "challenge", "proxy": "proxy_error", "error": "offline",
		"list_expired": "auth_expired", "list_challenge": "challenge",
		"list_missing": "offline", "list_null": "offline", "list_invalid": "offline",
	} {
		t.Run(mode, func(t *testing.T) {
			s, m := newLDStore(t, mode)
			ctx := t.Context()
			probe := s.LiandongProbe(ctx, nil)
			require.Equal(t, want, probe.Status, probe.Message)
			require.NotContains(t, probe.Message, "secret-token")
			m.mu.Lock()
			calls := append([]string(nil), m.merchantCalls...)
			m.mu.Unlock()
			if mode == "ok" || strings.HasPrefix(mode, "list_") {
				require.Equal(t, []string{"/merchantApi/user/userinfo", "/merchantApi/order/list"}, calls)
			} else {
				require.NotContains(t, calls, "/merchantApi/order/list")
			}
			if strings.HasPrefix(mode, "list_") {
				require.False(t, probe.MerchantReady)
				require.True(t, strings.HasPrefix(probe.Message, "商户订单列表接口检测失败："), probe.Message)
			}
			if mode != "ok" {
				require.False(t, probe.OK)
				return
			}
			require.True(t, probe.OK)
			require.True(t, probe.MerchantReady)
			require.EqualValues(t, 37, probe.ChannelID)
			require.Len(t, probe.ShopProducts, 1)
			require.Equal(t, "ready", s.LiandongReadiness(ctx))
			catalog, e := s.LiandongCatalog(ctx)
			require.NoError(t, e)
			require.Equal(t, 1000, catalog.Prices[10])
			n, e := s.LiandongSyncPricingNow(ctx, nil)
			require.NoError(t, e)
			require.Equal(t, 2, n)
			m.mu.Lock()
			defer m.mu.Unlock()
			require.Equal(t, 1, m.params)
			require.Equal(t, 1, m.updates)
		})
	}
}

type ldCodes struct{ RedeemCodeRepository }

func (ldCodes) GetByCode(ctx context.Context, card string) (*RedeemCode, error) {
	c, e := dbent.TxFromContext(ctx).Client().RedeemCode.Query().Where(redeemcode.CodeEQ(card)).Only(ctx)
	if e != nil {
		return nil, e
	}
	return &RedeemCode{ID: c.ID, Code: c.Code, Type: c.Type, Status: c.Status, Value: c.Value}, nil
}
func (ldCodes) Use(ctx context.Context, id, uid int64) error {
	return dbent.TxFromContext(ctx).Client().RedeemCode.UpdateOneID(id).SetUsedBy(uid).SetStatus(StatusUsed).Exec(ctx)
}
func ldExec(t *testing.T, db *dbent.Client, q string, args ...any) {
	t.Helper()
	_, e := db.ExecContext(t.Context(), q, args...)
	require.NoError(t, e)
}
func ldScan(t *testing.T, db *dbent.Client, q string, dest ...any) {
	t.Helper()
	r, e := db.QueryContext(t.Context(), q)
	require.NoError(t, e)
	defer r.Close()
	require.True(t, r.Next())
	require.NoError(t, r.Scan(dest...))
}
func ldDatabase(t *testing.T, s *CatfkService, mode string) (*dbent.Client, int64) {
	db := newPaymentConfigServiceTestClient(t)
	for _, name := range []string{"431_catfk_orders.sql", "460_liandong_direct.sql"} {
		raw, e := os.ReadFile("../../migrations/" + name)
		require.NoError(t, e)
		ldExec(t, db, string(raw))
	}
	ldExec(t, db, `ALTER TABLE catfk_orders ADD COLUMN receipt_redeem_ids TEXT NOT NULL DEFAULT '{}';
 ALTER TABLE catfk_orders ADD COLUMN receipt_paid_amount NUMERIC;
 CREATE TABLE user_recharge_coupons(id INTEGER PRIMARY KEY,template_id INTEGER,user_id INTEGER,snapshot TEXT,source TEXT,status TEXT,order_id INTEGER,expires_at DATETIME,used_at DATETIME,created_at DATETIME);
 CREATE TABLE recharge_coupon_orders(order_id INTEGER PRIMARY KEY,coupon_id INTEGER,user_id INTEGER,original_amount NUMERIC,discount_amount NUMERIC,bonus_amount NUMERIC,currency TEXT,status TEXT,used_at DATETIME);`)
	u := db.User.Create().SetEmail("test@example.org").SetPasswordHash("hash").SetBalance(0).SaveX(t.Context())
	ldExec(t, db, `INSERT INTO user_recharge_coupons VALUES(17,1,$1,'{"name":"test","kind":"fixed","currency":"CNY","min_amount":10,"value":2,"valid_days":7}','test','available',NULL,$2,NULL,CURRENT_TIMESTAMP)`, u.ID, time.Now().Add(time.Hour))
	value := 10.0
	if mode == "wrong" {
		value = 5
	}
	db.RedeemCode.Create().SetCode("test-card").SetType(RedeemTypeBalance).SetStatus(StatusUnused).SetValue(value).SaveX(t.Context())
	users := &mockUserRepo{getByIDUser: &User{ID: u.ID, Email: u.Email}}
	users.updateBalanceFn = func(ctx context.Context, id int64, amount float64) error {
		return dbent.TxFromContext(ctx).Client().User.UpdateOneID(id).AddBalance(amount).Exec(ctx)
	}
	s.redeem = NewRedeemService(ldCodes{}, users, nil, nil, nil, db, nil, nil)
	return db, u.ID
}

func TestLiandongOrderLifecycle(t *testing.T) {
	for _, mode := range []string{"plain", "coupon", "refund", "amount", "wrong", "cancel", "cancelPaid", "lost", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s, m := newLDStore(t, mode)
			db, uid := ldDatabase(t, s, mode)
			var cid int64
			expected := json.Number("10.00")
			if mode == "coupon" || mode == "cancel" || mode == "rollback" {
				cid = 17
				expected = "8.00"
			}
			order, e := s.LiandongOrderWithCoupon(ctx, uid, 10, cid, expected, "site.test")
			if mode == "lost" {
				require.ErrorIs(t, e, errLDWaiting)
				var phase, trade string
				ldScan(t, db, `SELECT phase,COALESCE(trade_no,'') FROM liandong_tasks`, &phase, &trade)
				require.Equal(t, "creating", phase)
				require.Empty(t, trade)
				ldExec(t, db, `UPDATE liandong_tasks SET due_sec=0`)
				require.NoError(t, s.reconcileLiandong(ctx))
				order, e = s.LiandongOrderWithCoupon(ctx, uid, 10, cid, expected, "site.test")
			}
			require.NoError(t, e)
			require.Equal(t, ldQR, order.QRCode)
			require.Equal(t, expected, order.Total)
			retry, e := s.LiandongOrderWithCoupon(ctx, uid, 10, cid, expected, "site.test")
			require.NoError(t, e)
			require.Equal(t, order, retry)
			m.mu.Lock()
			assert.Equal(t, 1, m.orders)
			m.paid = mode != "cancel" && mode != "lost"
			m.mu.Unlock()
			if mode == "lost" {
				return
			}
			if cid != 0 {
				var status string
				ldScan(t, db, "SELECT status FROM user_recharge_coupons", &status)
				require.Equal(t, "reserved", status)
			}
			if mode == "rollback" {
				ldExec(t, db, "UPDATE recharge_coupon_orders SET status='released'")
			}
			var checked *CatfkOrder
			if mode == "cancel" || mode == "cancelPaid" {
				checked, e = s.LiandongCancel(ctx, uid, "trade")
			} else {
				checked, e = s.LiandongCheck(ctx, uid, "trade")
			}
			po := db.PaymentOrder.Query().OnlyX(ctx)
			require.Empty(t, po.RechargeCode)
			user := db.User.GetX(ctx, uid)
			card := db.RedeemCode.Query().Where(redeemcode.CodeEQ("test-card")).OnlyX(ctx)
			var phase string
			ldScan(t, db, "SELECT phase FROM liandong_tasks", &phase)
			switch mode {
			case "refund", "amount", "wrong", "rollback":
				require.ErrorIs(t, e, errLDInvalid)
				require.Zero(t, user.Balance)
				require.Equal(t, StatusUnused, card.Status)
				require.NotEqual(t, "redeemed", phase)
				require.NotEqual(t, OrderStatusCompleted, po.Status)
			case "cancel":
				require.NoError(t, e)
				require.Equal(t, "closed", checked.Status)
				require.Equal(t, "closed", phase)
				require.Equal(t, OrderStatusCancelled, po.Status)
				require.Zero(t, user.Balance)
				var status, ledger string
				ldScan(t, db, "SELECT c.status,o.status FROM user_recharge_coupons c JOIN recharge_coupon_orders o ON c.id=o.coupon_id WHERE c.order_id IS NULL", &status, &ledger)
				require.Equal(t, "available", status)
				require.Equal(t, "released", ledger)
			default:
				require.NoError(t, e)
				require.Equal(t, "redeemed", checked.Status)
				require.Equal(t, "redeemed", phase)
				require.Equal(t, OrderStatusCompleted, po.Status)
				require.Equal(t, 10.0, user.Balance)
				require.Equal(t, StatusUsed, card.Status)
				var ids string
				var paid float64
				ldScan(t, db, "SELECT receipt_redeem_ids,receipt_paid_amount FROM catfk_orders", &ids, &paid)
				require.Equal(t, fmt.Sprintf("{%d}", card.ID), ids)
				require.Equal(t, po.PayAmount, paid)
				if cid > 0 {
					var status, ledger string
					ldScan(t, db, "SELECT c.status,o.status FROM user_recharge_coupons c JOIN recharge_coupon_orders o ON c.order_id=o.order_id", &status, &ledger)
					require.Equal(t, "used", status)
					require.Equal(t, "used", ledger)
				}
				_, e = s.LiandongCheck(ctx, uid, "trade")
				require.NoError(t, e)
				require.Equal(t, 10.0, db.User.GetX(ctx, uid).Balance)
				m.mu.Lock()
				defer m.mu.Unlock()
				require.Equal(t, 1, m.queries)
				require.Equal(t, 1, m.details)
			}
		})
	}
}
func TestLiandongRedirect(t *testing.T) {
	for _, loc := range []string{"https://other.test" + ldTarget, "//example.com" + ldTarget, "https://example.com:8443" + ldTarget, "https://u@example.com" + ldTarget, ldTarget + "#frag", ldTarget + "&x=1", ldTarget + "2", "/wrong"} {
		calls := 0
		c := &liandongClient{cfg: LiandongDirectConfig{Origin: "https://example.com"}, httpClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: catfkTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			res := catfkFixtureResponse(302, "")
			res.Header.Set("Location", loc)
			return res, nil
		})}}
		_, err := c.fetchNativeQR(t.Context(), "trade", 1000)
		require.Error(t, err, loc)
		require.Equal(t, 1, calls)
	}
}

func TestLiandongShopCredentialScope(t *testing.T) {
	s := NewCatfkService(&SettingService{settingRepo: &paymentConfigSettingRepoStub{values: map[string]string{SettingKeyLiandongShopURL: "https://example.com/shop/first", SettingKeyLiandongMerchantToken: "old-token", SettingKeyLiandongMerchantCookie: "old-cookie"}}}, nil)
	next := "https://other.test/shop/second"
	cfg, e := s.loadLiandongConfig(t.Context(), &LiandongProbeOverride{ShopURL: &next})
	require.NoError(t, e)
	require.Empty(t, cfg.MerchantToken)
	require.Empty(t, cfg.MerchantCookie)
	next = "https://example.com/shop/first/category"
	cfg, e = s.loadLiandongConfig(t.Context(), &LiandongProbeOverride{ShopURL: &next})
	require.NoError(t, e)
	require.Equal(t, "old-token", cfg.MerchantToken)
	require.Equal(t, "old-cookie", cfg.MerchantCookie)
}
