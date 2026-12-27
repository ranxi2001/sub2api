package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
)

const (
	liandongBrowserUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	liandongMaxJSONBytes = 2 << 20
	liandongMaxHTMLBytes = 512 << 10
	liandongHTTPTimeout  = 12 * time.Second
)

var (
	ldPriceHTMLRe   = regexp.MustCompile(`<div\s+class="price[^"]*">\s*<span>\s*([0-9]+(?:[.][0-9]{1,2})?)\s*</span>`)
	ldPayTypeHTMLRe = regexp.MustCompile(`(?s)<div\s+class="pay_type[^"]*">.{0,400}?<span>\s*微信\s*</span>`)
	ldQRImgRe1      = regexp.MustCompile(`<img\s+[^>]*src="([^"]*generateQrcode\.html\?[^"]+)"[^>]*class="code"`)
	ldQRImgRe2      = regexp.MustCompile(`<img\s+[^>]*class="code"[^>]*src="([^"]*generateQrcode\.html\?[^"]+)"`)
	ldFaceNameRe    = regexp.MustCompile(`(?i)(\d{1,5})\s*(?:\$|usd|美元|刀)`)
	ldGoodsLinkRe   = regexp.MustCompile(`/item/([A-Za-z0-9_-]{1,128})$`)
)

type liandongHTTPClientFactory func(proxyURL string) (*http.Client, error)

func defaultLiandongHTTPClient(proxyURL string) (*http.Client, error) {
	base, err := httpclient.GetClient(httpclient.Options{
		ProxyURL:              proxyURL,
		ValidateResolvedIP:    proxyURL == "",
		Timeout:               liandongHTTPTimeout,
		ResponseHeaderTimeout: liandongHTTPTimeout,
	})
	if err != nil {
		return nil, errLDProxyUnavailable
	}
	clone := *base
	clone.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &clone, nil
}

type liandongClient struct {
	httpClient *http.Client
	cfg        LiandongDirectConfig
}

func (s *CatfkService) newLiandongClient(ctx context.Context, cfg LiandongDirectConfig) (*liandongClient, resolvedLiandongProxy, error) {
	proxyInfo, err := s.resolveLiandongProxy(ctx, cfg)
	if err != nil {
		return nil, proxyInfo, err
	}
	factory := defaultLiandongHTTPClient
	if s != nil && s.ldClientFactory != nil {
		factory = s.ldClientFactory
	}
	hc, err := factory(proxyInfo.URL)
	if err != nil {
		return nil, proxyInfo, errLDProxyUnavailable
	}
	return &liandongClient{httpClient: hc, cfg: cfg}, proxyInfo, nil
}

func isLiandongChallengeBody(raw []byte) bool {
	lower := bytes.ToLower(raw)
	return bytes.Contains(lower, []byte("captcha")) ||
		bytes.Contains(lower, []byte("aliyuncaptcha")) ||
		bytes.Contains(lower, []byte("geetest")) ||
		bytes.Contains(raw, []byte("滑动验证")) ||
		bytes.Contains(raw, []byte("安全验证"))
}

func parseCentsStrict(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if !regexp.MustCompile(`^[0-9]{1,9}(?:[.][0-9]{1,8})?$`).MatchString(s) {
		return 0, fmt.Errorf("invalid money format")
	}
	parts := strings.SplitN(s, ".", 2)
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, err
	}
	frac := int64(0)
	if len(parts) == 2 {
		f := parts[1]
		if len(f) > 2 {
			for _, ch := range f[2:] {
				if ch != '0' {
					return 0, fmt.Errorf("sub-cent precision not allowed")
				}
			}
			f = f[:2]
		}
		if len(f) == 1 {
			f += "0"
		}
		frac, err = strconv.ParseInt(f, 10, 64)
		if err != nil {
			return 0, err
		}
	}
	total := whole*100 + frac
	if total < 0 || total > math.MaxInt32 {
		return 0, fmt.Errorf("money out of range")
	}
	return int(total), nil
}

func parseJSONNumberCents(n json.Number) (int, error) {
	s := strings.TrimSpace(n.String())
	if s == "" {
		return 0, nil
	}
	return parseCentsStrict(s)
}

func (c *liandongClient) postShop(ctx context.Context, endpoint string, payload any, visitor string, data any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return errLDOffline
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Origin+"/shopApi/"+endpoint, bytes.NewReader(body))
	if err != nil {
		return errLDOffline
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", c.cfg.Origin)
	req.Header.Set("Referer", c.cfg.ShopURL)
	req.Header.Set("User-Agent", liandongBrowserUA)
	if visitor != "" {
		req.Header.Set("Visitorid", visitor)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if c.cfg.ProxyID > 0 || c.cfg.ProxyURL != "" {
			return errLDProxyUnavailable
		}
		return errLDOffline
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, liandongMaxJSONBytes+1))
	if err != nil || len(raw) > liandongMaxJSONBytes {
		return errLDOffline
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests || isLiandongChallengeBody(raw) {
		return errLDChallenge
	}
	if resp.StatusCode != http.StatusOK {
		return errLDOffline
	}
	var env struct {
		Code *int            `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil || env.Code == nil {
		return errLDOffline
	}
	if paid, ok := data.(*bool); ok && endpoint == "Pay/query" {
		if *env.Code != 0 && *env.Code != 1 {
			return errLDOffline
		}
		*paid = *env.Code == 1
		return nil
	}
	if *env.Code != 1 {
		return errLDOffline
	}
	if data != nil {
		d := json.NewDecoder(bytes.NewReader(env.Data))
		d.UseNumber()
		if err := d.Decode(data); err != nil {
			return errLDOffline
		}
	}
	return nil
}

func (c *liandongClient) postMerchant(ctx context.Context, endpoint string, payload any, data any) error {
	if strings.TrimSpace(c.cfg.MerchantToken) == "" {
		return errLDAuthExpired
	}
	if payload == nil {
		payload = map[string]any{}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errLDOffline
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Origin+"/merchantApi/"+endpoint, bytes.NewReader(body))
	if err != nil {
		return errLDOffline
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", c.cfg.Origin)
	req.Header.Set("Referer", c.cfg.Origin+"/merchant/order/list")
	req.Header.Set("User-Agent", liandongBrowserUA)
	req.Header.Set("Merchant-Token", c.cfg.MerchantToken)
	if c.cfg.MerchantCookie != "" {
		req.Header.Set("Cookie", c.cfg.MerchantCookie)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if c.cfg.ProxyID > 0 || c.cfg.ProxyURL != "" {
			return errLDProxyUnavailable
		}
		return errLDOffline
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, liandongMaxJSONBytes+1))
	if err != nil || len(raw) > liandongMaxJSONBytes {
		return errLDOffline
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return errLDAuthExpired
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests || isLiandongChallengeBody(raw) {
		return errLDChallenge
	}
	if resp.StatusCode != http.StatusOK {
		return errLDOffline
	}
	var env struct {
		Code *int            `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil || env.Code == nil {
		return errLDOffline
	}
	if *env.Code == 401 {
		return errLDAuthExpired
	}
	if *env.Code != 1 {
		return infraerrors.ServiceUnavailable("LIANDONG_MERCHANT_ERROR", "Liandong merchant API error")
	}
	if data != nil {
		d := json.NewDecoder(bytes.NewReader(env.Data))
		d.UseNumber()
		if err := d.Decode(data); err != nil {
			return errLDOffline
		}
	}
	return nil
}

func (c *liandongClient) probeMerchantOrderList(ctx context.Context) error {
	var res struct {
		List []json.RawMessage `json:"list"`
	}
	if err := c.postMerchant(ctx, "order/list", map[string]any{
		"current": 1, "pageSize": 1, "status": 999, "trade_no": "",
		"contact": "LD_PROBE_NONEXISTENT_0000", "card_no": "", "start_time": 0, "end_time": 0,
	}, &res); err != nil {
		return err
	}
	// An empty array is valid, but a missing or null list is not.
	if res.List == nil {
		return errLDOffline
	}
	return nil
}

type liandongMerchantProfile struct {
	Username        string
	DefaultFeePayer *int
	RawParams       map[string]any
}

func (c *liandongClient) merchantUserInfo(ctx context.Context) (*liandongMerchantProfile, error) {
	var res struct {
		Username string         `json:"username"`
		Nickname string         `json:"nickname"`
		Email    string         `json:"email"`
		Params   map[string]any `json:"params"`
	}
	if err := c.postMerchant(ctx, "user/userinfo", map[string]any{}, &res); err != nil {
		return nil, err
	}
	profile := &liandongMerchantProfile{
		Username:  firstNonEmpty(strings.TrimSpace(res.Username), strings.TrimSpace(res.Nickname), strings.TrimSpace(res.Email)),
		RawParams: res.Params,
	}
	if res.Params != nil {
		if raw, ok := res.Params["default_fee_payer"]; ok {
			if n, ok := jsonAnyInt(raw); ok {
				profile.DefaultFeePayer = &n
			}
		}
	}
	return profile, nil
}

type liandongChannel struct {
	ID      int64
	Code    string
	RateBps int
}

func (c *liandongClient) weixinNativeChannel(ctx context.Context) (*liandongChannel, error) {
	var channels []struct {
		ID     json.Number `json:"id"`
		Code   string      `json:"code"`
		Status json.Number `json:"status"`
		Rate   json.Number `json:"rate"`
	}
	if err := c.postShop(ctx, "Shop/getUserChannel", map[string]any{"token": c.cfg.ShopToken}, "", &channels); err != nil {
		return nil, err
	}
	var matched *liandongChannel
	for _, ch := range channels {
		status, _ := ch.Status.Int64()
		id, err := ch.ID.Int64()
		if err != nil || id <= 0 || ch.Code != liandongNativeChannelCode || status != 1 {
			continue
		}
		rateBps, err := parseJSONNumberCents(ch.Rate)
		if err != nil || rateBps < 0 || rateBps > 1000 {
			continue
		}
		if matched != nil {
			return nil, errLDOffline
		}
		matched = &liandongChannel{ID: id, Code: ch.Code, RateBps: rateBps}
	}
	if matched == nil {
		return nil, errLDOffline
	}
	return matched, nil
}

type liandongGoodsPrice struct {
	OrigFen         int
	TotalFen        int
	FeeFen          int
	FeePayer        *int
	CouponAvailable bool
	CouponPriceFen  int
}

func (c *liandongClient) getGoodsPrice(ctx context.Context, goodsKey string, channelID int64, couponCode, visitor string) (*liandongGoodsPrice, error) {
	var raw struct {
		OriginalAmount  json.Number `json:"original_amount"`
		TotalAmount     json.Number `json:"total_amount"`
		Fee             json.Number `json:"fee"`
		FeePayer        json.Number `json:"fee_payer"`
		CouponAvailable json.Number `json:"coupon_available"`
		CouponPrice     json.Number `json:"coupon_price"`
	}
	params := map[string]any{
		"goods_key":   goodsKey,
		"quantity":    1,
		"coupon_code": couponCode,
		"channel_id":  channelID,
	}
	if err := c.postShop(ctx, "Shop/getGoodsPrice", params, visitor, &raw); err != nil {
		return nil, err
	}
	origFen, err := parseJSONNumberCents(raw.OriginalAmount)
	if err != nil {
		return nil, errLDInvalid
	}
	totalFen, err := parseJSONNumberCents(raw.TotalAmount)
	if err != nil {
		return nil, errLDInvalid
	}
	feeFen, err := parseJSONNumberCents(raw.Fee)
	if err != nil {
		return nil, errLDInvalid
	}
	couponFen, err := parseJSONNumberCents(raw.CouponPrice)
	if err != nil {
		return nil, errLDInvalid
	}
	out := &liandongGoodsPrice{
		OrigFen:         origFen,
		TotalFen:        totalFen,
		FeeFen:          feeFen,
		CouponAvailable: strings.TrimSpace(raw.CouponAvailable.String()) == "1",
		CouponPriceFen:  couponFen,
	}
	if s := strings.TrimSpace(raw.FeePayer.String()); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			out.FeePayer = &n
		}
	}
	return out, nil
}

type liandongShopGoodsItem struct {
	GoodsKey      string      `json:"goods_key"`
	GoodsType     string      `json:"goods_type"`
	Name          string      `json:"name"`
	Price         json.Number `json:"price"`
	ContactFormat string      `json:"contact_format"`
	Extend        struct {
		StockCount json.Number `json:"stock_count"`
		LimitCount json.Number `json:"limit_count"`
	} `json:"extend"`
}

func (c *liandongClient) listStorefrontGoods(ctx context.Context) ([]liandongShopGoodsItem, error) {
	categoryID := int64(0)
	if c.cfg.Category != "" {
		var categories []struct {
			ID json.Number `json:"id"`
		}
		if err := c.postShop(ctx, "Shop/categoryList", map[string]any{
			"token":        c.cfg.ShopToken,
			"goods_type":   "card",
			"category_key": c.cfg.Category,
		}, "", &categories); err != nil || len(categories) == 0 {
			return nil, errLDOffline
		}
		id, err := categories[0].ID.Int64()
		if err != nil || id <= 0 {
			return nil, errLDOffline
		}
		categoryID = id
	}
	var res struct {
		List []liandongShopGoodsItem `json:"list"`
	}
	if err := c.postShop(ctx, "Shop/goodsList", map[string]any{
		"token":       c.cfg.ShopToken,
		"goods_type":  "card",
		"category_id": categoryID,
		"keywords":    "",
		"current":     1,
		"pageSize":    1000,
	}, "", &res); err != nil {
		return nil, err
	}
	return res.List, nil
}

func suggestLiandongFace(name string, priceRaw string) int {
	if m := ldFaceNameRe.FindStringSubmatch(name); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n <= 100000 {
			return n
		}
	}
	if fen, err := parseCentsStrict(priceRaw); err == nil && fen >= 100 && fen%100 == 0 {
		return fen / 100
	}
	return 0
}

type liandongCatalogSnapshot struct {
	ChannelID    int64
	ChannelRate  int
	FeeRate      int
	Faces        []int
	Prices       map[int]int
	ShopProducts []LiandongShopProduct
}

func (c *liandongClient) fetchCatalog(ctx context.Context) (*liandongCatalogSnapshot, error) {
	ch, err := c.weixinNativeChannel(ctx)
	if err != nil {
		return nil, err
	}
	items, err := c.listStorefrontGoods(ctx)
	if err != nil {
		return nil, err
	}
	faceByKey := c.cfg.goodsKeyToFace()
	quotes := make(map[int]int)
	products := make([]LiandongShopProduct, 0, len(items))
	buyerPaysFee := false
	for _, item := range items {
		stock, _ := item.Extend.StockCount.Int64()
		limit, _ := item.Extend.LimitCount.Int64()
		if item.GoodsType != "" && item.GoodsType != "card" {
			continue
		}
		products = append(products, LiandongShopProduct{
			GoodsKey:      item.GoodsKey,
			Name:          item.Name,
			Price:         item.Price.String(),
			Stock:         max(0, int(stock)),
			Minimum:       max(1, int(limit)),
			ContactFormat: item.ContactFormat,
			SuggestedFace: suggestLiandongFace(item.Name, item.Price.String()),
		})
		face := faceByKey[item.GoodsKey]
		if face <= 0 {
			continue
		}
		if stock <= 0 || limit > 1 {
			continue
		}
		if item.ContactFormat != "" && item.ContactFormat != "any" {
			continue
		}
		priceFen, err := parseJSONNumberCents(item.Price)
		if err != nil || !ldValidFen(face, priceFen) {
			continue
		}
		q, err := c.getGoodsPrice(ctx, item.GoodsKey, ch.ID, "", "")
		if err != nil {
			continue
		}
		if q.OrigFen != priceFen || !ldValidFen(face, q.TotalFen) {
			continue
		}
		if q.FeePayer != nil {
			if *q.FeePayer == 0 && q.TotalFen != q.OrigFen {
				continue
			}
			if *q.FeePayer == 1 {
				if q.TotalFen != q.OrigFen+q.FeeFen {
					continue
				}
				buyerPaysFee = true
			}
		} else if q.TotalFen > q.OrigFen {
			buyerPaysFee = true
		}
		quotes[face] = q.TotalFen
	}
	faces := make([]int, 0, len(quotes))
	for face := range quotes {
		faces = append(faces, face)
	}
	// sort ascending
	for i := 0; i < len(faces); i++ {
		for j := i + 1; j < len(faces); j++ {
			if faces[j] < faces[i] {
				faces[i], faces[j] = faces[j], faces[i]
			}
		}
	}
	feeRate := 0
	if len(quotes) > 0 && buyerPaysFee {
		feeRate = ch.RateBps / 100
	}
	return &liandongCatalogSnapshot{
		ChannelID:    ch.ID,
		ChannelRate:  ch.RateBps / 100,
		FeeRate:      feeRate,
		Faces:        faces,
		Prices:       quotes,
		ShopProducts: products,
	}, nil
}

func (c *liandongClient) createStorefrontOrder(ctx context.Context, goodsKey string, channelID int64, couponCode, contact, visitor string, expectedFen int) (tradeNo, nativeQR string, err error) {
	var res struct {
		TradeNo     string      `json:"trade_no"`
		TotalAmount json.Number `json:"total_amount"`
		QRCode      string      `json:"qrcode"`
		CodeURL     string      `json:"code_url"`
	}
	params := map[string]any{
		"goods_key":        goodsKey,
		"quantity":         1,
		"coupon_code":      couponCode,
		"channel_id":       channelID,
		"contact":          contact,
		"query_password":   "",
		"select_cards_ids": []int{},
		"extend":           map[string]any{},
	}
	if err := c.postShop(ctx, "Pay/order", params, visitor, &res); err != nil {
		return "", "", err
	}
	if !catfkTradePattern.MatchString(res.TradeNo) {
		return "", "", errLDInvalid
	}
	gotFen, err := parseJSONNumberCents(res.TotalAmount)
	if err != nil || gotFen != expectedFen {
		return "", "", errLDInvalid
	}
	qr := firstNonEmpty(strings.TrimSpace(res.QRCode), strings.TrimSpace(res.CodeURL))
	if qr == "" {
		qr, err = c.fetchNativeQR(ctx, res.TradeNo, expectedFen)
		if err != nil {
			return res.TradeNo, "", err
		}
	}
	if !liandongQRPattern.MatchString(qr) {
		return res.TradeNo, "", errLDInvalid
	}
	return res.TradeNo, qr, nil
}

func (c *liandongClient) fetchNativeQR(ctx context.Context, tradeNo string, expectedFen int) (string, error) {
	if !catfkTradePattern.MatchString(tradeNo) {
		return "", errLDInvalid
	}
	expectedTarget := "/payApi/WeixinNative/pay.html?trade_no=" + tradeNo
	firstReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.Origin+"/shopApi/Pay/payment?trade_no="+url.QueryEscape(tradeNo), nil)
	if err != nil {
		return "", errLDOffline
	}
	firstReq.Header.Set("User-Agent", liandongBrowserUA)
	firstReq.Header.Set("Referer", c.cfg.ShopURL)
	firstResp, err := c.httpClient.Do(firstReq)
	if err != nil {
		return "", errLDOffline
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(firstResp.Body, 64<<10))
	_ = firstResp.Body.Close()

	if firstResp.StatusCode != http.StatusFound {
		return "", errLDOffline
	}
	loc := firstResp.Header.Get("Location")
	target, e := url.Parse(loc)
	if e != nil || target.User != nil || target.RawPath != "" || strings.Contains(loc, "#") || target.RequestURI() != expectedTarget {
		return "", errLDInvalid
	}
	if loc != expectedTarget && (!target.IsAbs() || !strings.EqualFold(target.Scheme+"://"+target.Host, c.cfg.Origin)) {
		return "", errLDInvalid
	}

	secondReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.Origin+expectedTarget, nil)
	if err != nil {
		return "", errLDOffline
	}
	secondReq.Header.Set("User-Agent", liandongBrowserUA)
	secondReq.Header.Set("Referer", c.cfg.ShopURL)
	secondResp, err := c.httpClient.Do(secondReq)
	if err != nil {
		return "", errLDOffline
	}
	defer func() { _ = secondResp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(secondResp.Body, liandongMaxHTMLBytes+1))
	if err != nil || secondResp.StatusCode != http.StatusOK || len(raw) > liandongMaxHTMLBytes {
		return "", errLDOffline
	}
	if isLiandongChallengeBody(raw) {
		return "", errLDChallenge
	}
	return extractWeixinNativeQR(string(raw), tradeNo, expectedFen)
}

func extractWeixinNativeQR(pageHTML, expectedTrade string, expectedFen int) (string, error) {
	if len(pageHTML) > liandongMaxHTMLBytes {
		return "", errLDInvalid
	}
	if !strings.Contains(pageHTML, "订单号："+expectedTrade) || !strings.Contains(pageHTML, `data-clipboard-text="`+expectedTrade+`"`) {
		return "", errLDInvalid
	}
	priceMatch := ldPriceHTMLRe.FindStringSubmatch(pageHTML)
	if len(priceMatch) != 2 {
		return "", errLDInvalid
	}
	gotFen, err := parseCentsStrict(priceMatch[1])
	if err != nil || gotFen != expectedFen {
		return "", errLDInvalid
	}
	if !ldPayTypeHTMLRe.MatchString(pageHTML) {
		return "", errLDInvalid
	}
	imgMatch := ldQRImgRe1.FindStringSubmatch(pageHTML)
	if len(imgMatch) != 2 {
		imgMatch = ldQRImgRe2.FindStringSubmatch(pageHTML)
	}
	if len(imgMatch) != 2 {
		return "", errLDInvalid
	}
	src := html.UnescapeString(imgMatch[1])
	parsed, err := url.Parse(src)
	if err != nil || parsed.Host != "" || parsed.Scheme != "" || parsed.RawPath != "" || parsed.Fragment != "" || parsed.Path != "/payApi/common/generateQrcode.html" {
		return "", errLDInvalid
	}
	vals := parsed.Query()["str"]
	if len(vals) != 1 {
		return "", errLDInvalid
	}
	candidate := vals[0]
	if strings.HasPrefix(strings.ToLower(candidate), "weixin%3a") {
		if unescaped, e := url.QueryUnescape(candidate); e == nil {
			candidate = unescaped
		}
	}
	if !liandongQRPattern.MatchString(candidate) {
		return "", errLDInvalid
	}
	return candidate, nil
}

func (c *liandongClient) queryPaid(ctx context.Context, tradeNo, visitor string) (bool, error) {
	var paid bool
	if err := c.postShop(ctx, "Pay/query", map[string]any{"trade_no": tradeNo}, visitor, &paid); err != nil {
		return false, err
	}
	return paid, nil
}

type liandongMerchantOrderCheck struct {
	Found   bool
	State   string // "pending", "paid", "delivered", "closed", "refunded"
	TradeNo string
	Card    string
	Status  int
}

func (c *liandongClient) inspectMerchantOrder(ctx context.Context, contact, tradeNo, expectedGoods string, expectedPayFen, expectedDiscountFen int, expectedCoupon string) (*liandongMerchantOrderCheck, error) {
	var listRes struct {
		Total json.Number      `json:"total"`
		List  []map[string]any `json:"list"`
	}
	if err := c.postMerchant(ctx, "order/list", map[string]any{
		"current":    1,
		"pageSize":   20,
		"status":     999,
		"trade_no":   tradeNo,
		"contact":    contact,
		"card_no":    "",
		"start_time": 0,
		"end_time":   0,
	}, &listRes); err != nil {
		return nil, err
	}
	matched := make([]map[string]any, 0, len(listRes.List))
	for _, row := range listRes.List {
		if row == nil {
			continue
		}
		if tradeNo != "" {
			if jsonAnyString(row["trade_no"]) == tradeNo {
				matched = append(matched, row)
			}
		} else {
			if jsonAnyString(row["contact"]) == contact {
				matched = append(matched, row)
			}
		}
	}
	total, parseErr := listRes.Total.Int64()
	if parseErr == nil && total == 0 && len(listRes.List) == 0 {
		return &liandongMerchantOrderCheck{Found: false}, nil
	}
	if len(matched) != 1 || (tradeNo == "" && (parseErr != nil || total != 1)) {
		return nil, errLDInvalid
	}
	row := matched[0]
	resolvedTrade := jsonAnyString(row["trade_no"])
	if !catfkTradePattern.MatchString(resolvedTrade) {
		return nil, errLDInvalid
	}
	st, ok := jsonAnyInt(row["status"])
	if !ok || jsonAnyString(row["contact"]) != contact {
		return nil, errLDInvalid
	}
	if tradeNo != "" {
		switch st {
		case 0:
			return &liandongMerchantOrderCheck{Found: true, State: "pending", TradeNo: resolvedTrade, Status: st}, nil
		case 2:
			return &liandongMerchantOrderCheck{Found: true, State: "closed", TradeNo: resolvedTrade, Status: st}, nil
		case 3:
			return &liandongMerchantOrderCheck{Found: true, State: "refunded", TradeNo: resolvedTrade, Status: st}, nil
		}
	}
	var detail map[string]any
	if err := c.postMerchant(ctx, "Order/orderInfo", map[string]any{"trade_no": resolvedTrade}, &detail); err != nil {
		return nil, err
	}
	return verifyLiandongMerchantDetail(row, detail, resolvedTrade, contact, expectedGoods, expectedPayFen, expectedDiscountFen, expectedCoupon)
}

func verifyLiandongMerchantDetail(listRow, detail map[string]any, expectedTrade, expectedContact, expectedGoods string, expectedPayFen, expectedDiscountFen int, expectedCoupon string) (*liandongMerchantOrderCheck, error) {
	if detail == nil || jsonAnyString(detail["trade_no"]) != expectedTrade || jsonAnyString(detail["contact"]) != expectedContact {
		return nil, errLDInvalid
	}
	status, ok := jsonAnyInt(detail["status"])
	if !ok {
		return nil, errLDInvalid
	}
	if status == 0 {
		return &liandongMerchantOrderCheck{Found: true, State: "pending", TradeNo: expectedTrade, Status: status}, nil
	}
	if status == 2 {
		return &liandongMerchantOrderCheck{Found: true, State: "closed", TradeNo: expectedTrade, Status: status}, nil
	}
	if status == 3 {
		return &liandongMerchantOrderCheck{Found: true, State: "refunded", TradeNo: expectedTrade, Status: status}, nil
	}
	if status != 1 {
		return nil, errLDInvalid
	}
	if rawRef, exists := detail["refunded"]; exists {
		if b, ok := rawRef.(bool); !ok || b {
			return nil, errLDInvalid
		}
	}
	qty, _ := jsonAnyInt(detail["quantity"])
	reissue, _ := jsonAnyInt(detail["reissue_sendout"])
	if qty != 1 || reissue != 0 {
		return nil, errLDInvalid
	}
	gotFen, err := parseCentsStrict(jsonAnyString(detail["total_amount"]))
	if err != nil || gotFen != expectedPayFen {
		return nil, errLDInvalid
	}
	if _, exists := detail["use_coupon"]; exists || expectedDiscountFen > 0 {
		useCoupon, _ := jsonAnyInt(detail["use_coupon"])
		if expectedDiscountFen > 0 {
			cpFen, err := parseCentsStrict(firstNonEmpty(jsonAnyString(detail["coupon_price"]), "0"))
			if err != nil || useCoupon != 1 || cpFen != expectedDiscountFen {
				return nil, errLDInvalid
			}
			if gotCode := jsonAnyString(detail["coupon_code"]); expectedCoupon != "" && gotCode != expectedCoupon {
				return nil, errLDInvalid
			}
		} else if useCoupon != 0 {
			return nil, errLDInvalid
		}
	}
	if _, exists := detail["identity"]; exists {
		parentID, _ := jsonAnyInt(detail["parent_id"])
		if jsonAnyString(detail["identity"]) != "user" || parentID != 0 {
			return nil, errLDInvalid
		}
	}
	goodsObj, _ := detail["goods"].(map[string]any)
	rowGoods, _ := listRow["goods"].(map[string]any)
	gtype := firstNonEmpty(jsonAnyString(goodsObj["goods_type"]), jsonAnyString(rowGoods["goods_type"]))
	if gtype != "" && gtype != "card" {
		return nil, errLDInvalid
	}
	gkey := firstNonEmpty(extractLiandongGoodsKey(goodsObj), extractLiandongGoodsKey(rowGoods))
	if gkey == "" || gkey != expectedGoods {
		return nil, errLDInvalid
	}
	if ch, ok := detail["channel"].(map[string]any); ok {
		pt, _ := ch["paytype"].(map[string]any)
		code := jsonAnyString(ch["code"])
		ptName := jsonAnyString(pt["name"])
		if code != "" && code != liandongNativeChannelCode && ptName != "微信扫码" {
			return nil, errLDInvalid
		}
	}
	respObj, _ := detail["response"].(map[string]any)
	cards := extractStringSlice(respObj["cards"])
	if rawSendout, exists := detail["sendout"]; exists {
		sendout, ok := jsonAnyInt(rawSendout)
		if !ok {
			return nil, errLDInvalid
		}
		if sendout == 0 && len(cards) == 0 {
			return &liandongMerchantOrderCheck{Found: true, State: "paid", TradeNo: expectedTrade, Status: 1}, nil
		}
		if sendout != 1 {
			return nil, errLDInvalid
		}
	} else if len(cards) == 0 {
		return &liandongMerchantOrderCheck{Found: true, State: "paid", TradeNo: expectedTrade, Status: 1}, nil
	}
	if len(cards) != 1 {
		return nil, errLDInvalid
	}
	card := strings.TrimSpace(cards[0])
	if card == "" || len(card) > 256 {
		return nil, errLDInvalid
	}
	return &liandongMerchantOrderCheck{Found: true, State: "delivered", TradeNo: expectedTrade, Card: card, Status: 1}, nil
}

func (c *liandongClient) syncMerchantPricing(ctx context.Context, targets map[string]int) (int, error) {
	if len(targets) == 0 {
		return 0, nil
	}
	updated := 0
	profile, err := c.merchantUserInfo(ctx)
	if err != nil {
		return 0, err
	}
	if profile.DefaultFeePayer != nil && *profile.DefaultFeePayer != 0 {
		sp := profile.RawParams
		getOr := func(key string, def int) any {
			if sp != nil && sp[key] != nil {
				return sp[key]
			}
			return def
		}
		if err := c.postMerchant(ctx, "shop/updateParams", map[string]any{
			"params": map[string]any{
				"show_category_all":  getOr("show_category_all", 0),
				"show_sell_count":    getOr("show_sell_count", 0),
				"show_deposit_money": getOr("show_deposit_money", 0),
				"default_fee_payer":  0,
				"cash_type":          getOr("cash_type", 1),
			},
		}, nil); err != nil {
			return updated, err
		}
		updated++
	}

	var goodsList struct {
		List []map[string]any `json:"list"`
	}
	if err := c.postMerchant(ctx, "Goods/list", map[string]any{
		"current":    1,
		"pageSize":   100,
		"goods_type": "card",
		"status":     999,
		"name":       "",
		"is_proxy":   0,
	}, &goodsList); err != nil {
		return updated, err
	}
	for _, g := range goodsList.List {
		if g == nil {
			continue
		}
		if pid, _ := jsonAnyInt(g["parent_id"]); pid != 0 {
			continue
		}
		gkey := extractLiandongGoodsKey(g)
		targetFen := targets[gkey]
		if gkey == "" || targetFen <= 0 {
			continue
		}
		gid, ok := jsonAnyInt(g["id"])
		if !ok || gid <= 0 {
			continue
		}
		var info map[string]any
		if err := c.postMerchant(ctx, "Goods/info", map[string]any{"id": gid}, &info); err != nil {
			return updated, err
		}
		if id, ok := jsonAnyInt(info["id"]); !ok || id != gid {
			return updated, errLDInvalid
		}
		if key := extractLiandongGoodsKey(info); key != "" && key != gkey {
			return updated, errLDInvalid
		}
		curFen, err := parseCentsStrict(jsonAnyString(info["price"]))
		curPayer, _ := jsonAnyInt(info["fee_payer"])
		curCoupon, _ := jsonAnyInt(info["coupon_status"])
		if err == nil && curFen == targetFen && curPayer == 0 && curCoupon == 1 {
			continue
		}
		payload := defaultLiandongGoodsPayload()
		for k, v := range info {
			payload[k] = v
		}
		if ext, ok := info["extend"].(map[string]any); ok {
			mergedExt := defaultLiandongGoodsExtend()
			for k, v := range ext {
				mergedExt[k] = v
			}
			payload["extend"] = mergedExt
		}
		payload["price"] = math.Round(float64(targetFen)) / 100.0
		payload["fee_payer"] = 0
		payload["coupon_status"] = 1
		if err := c.postMerchant(ctx, "Goods/update", payload, nil); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}

func (c *liandongClient) mintMerchantCoupon(ctx context.Context, ref string, origFen, discountFen int) (string, error) {
	cleanRef := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(ref, "")
	if len(cleanRef) > 12 {
		cleanRef = cleanRef[:12]
	}
	if cleanRef == "" || origFen <= 0 || discountFen <= 0 || discountFen >= origFen {
		return "", errLDInvalid
	}
	nowSec := time.Now().Unix()
	cname := "S2-" + cleanRef
	discYuan := math.Round(float64(discountFen)) / 100.0
	limitYuan := math.Round(float64(origFen)) / 100.0

	findBatch := func() (int, error) {
		var cur struct {
			List []map[string]any `json:"list"`
		}
		if err := c.postMerchant(ctx, "SalesCoupon/list", map[string]any{
			"current":  1,
			"pageSize": 20,
			"name":     cname,
		}, &cur); err != nil {
			return 0, err
		}
		for _, item := range cur.List {
			if jsonAnyString(item["name"]) == cname {
				if id, ok := jsonAnyInt(item["id"]); ok && id > 0 {
					return id, nil
				}
			}
		}
		return 0, nil
	}

	batchID, err := findBatch()
	if err != nil {
		return "", err
	}
	if batchID == 0 {
		if err := c.postMerchant(ctx, "SalesCoupon/update", map[string]any{
			"id":               0,
			"type":             1,
			"name":             cname,
			"discount_type":    1,
			"amount":           discYuan,
			"rebate":           0,
			"discount_limit":   limitYuan,
			"target_goods_ids": []int{},
			"create_time":      0,
			"start_time":       nowSec - 300,
			"expire_time":      nowSec + 7200,
			"count":            1,
		}, nil); err != nil {
			return "", err
		}
		batchID, err = findBatch()
		if err != nil {
			return "", err
		}
	}
	if batchID <= 0 {
		return "", errLDOffline
	}
	var codes struct {
		List []map[string]any `json:"list"`
	}
	if err := c.postMerchant(ctx, "SalesCoupon/codeList", map[string]any{
		"current":   1,
		"pageSize":  10,
		"code":      "",
		"coupon_id": batchID,
	}, &codes); err != nil {
		return "", err
	}
	for _, row := range codes.List {
		st, ok := jsonAnyInt(row["status"])
		code := strings.TrimSpace(jsonAnyString(row["code"]))
		if ok && st == 0 && liandongCouponPattern.MatchString(code) {
			return code, nil
		}
	}
	return "", errLDOffline
}

func defaultLiandongGoodsPayload() map[string]any {
	return map[string]any{
		"goods_type":        "card",
		"id":                0,
		"name":              "",
		"image":             "",
		"category_id":       "",
		"price":             0,
		"market_price":      0,
		"description":       "",
		"sort":              0,
		"coupon_status":     1,
		"status":            0,
		"fee_payer":         0,
		"show":              1,
		"contact_format":    "any",
		"agent_status":      0,
		"agent_price1":      0,
		"agent_price2":      0,
		"agent_price3":      0,
		"agent_price_limit": 0,
		"description_sync":  0,
		"name_sync":         0,
		"parent_id":         0,
		"cost_price":        0,
		"add_type":          1,
		"add_rate":          0,
		"add_price":         0,
		"extend":            defaultLiandongGoodsExtend(),
	}
}

func defaultLiandongGoodsExtend() map[string]any {
	return map[string]any{
		"instructions":          "",
		"stock_notice":          0,
		"lock_card":             0,
		"limit_count":           1,
		"limit_count_max":       0,
		"show_stock_type":       0,
		"send_order":            0,
		"query_password_status": 0,
	}
}

func extractLiandongGoodsKey(obj map[string]any) string {
	if obj == nil {
		return ""
	}
	if key := strings.TrimSpace(jsonAnyString(obj["goods_key"])); key != "" {
		return key
	}
	if link := strings.TrimSpace(jsonAnyString(obj["link"])); link != "" {
		if m := ldGoodsLinkRe.FindStringSubmatch(link); len(m) == 2 {
			return m[1]
		}
	}
	return ""
}

func extractStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func jsonAnyString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	default:
		return ""
	}
}

func jsonAnyInt(v any) (int, bool) {
	n, ok := jsonAnyInt64(v)
	if !ok {
		return 0, false
	}
	return int(n), true
}

func jsonAnyInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n, true
		}
		if f, err := t.Float64(); err == nil && f == math.Trunc(f) {
			return int64(f), true
		}
	case float64:
		if t == math.Trunc(t) {
			return int64(t), true
		}
	case int:
		return int64(t), true
	case int64:
		return t, true
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func classifyLiandongError(err error) (status, message string) {
	if err == nil {
		return "ready", "OK"
	}
	if errors.Is(err, errLDProxyUnavailable) {
		return "proxy_error", err.Error()
	}
	if errors.Is(err, errLDAuthExpired) {
		return "auth_expired", err.Error()
	}
	if errors.Is(err, errLDChallenge) {
		return "challenge", err.Error()
	}
	return "offline", err.Error()
}
