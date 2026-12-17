package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	catfkShopPattern  = regexp.MustCompile(`^https://catfk\.com/shop/([A-Za-z0-9_-]{1,128})(?:/([A-Za-z0-9_-]{1,128}))?$`)
	catfkTradePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	errCatfkUpstream  = infraerrors.ServiceUnavailable("CATFK_UNAVAILABLE", "Catfk service unavailable")
)

func ValidCatfkShopURL(raw string) bool {
	return catfkShopPattern.MatchString(raw)
}

func enabledCatfkShopURL(settings map[string]string) string {
	shopURL := settings[SettingKeyCatfkShopURL]
	if settings[SettingKeyCatfkEnabled] != "true" || !ValidCatfkShopURL(shopURL) {
		return ""
	}
	return shopURL
}

func withoutCatfkEmbed(raw, shopURL string) string {
	var items []json.RawMessage
	if !ValidCatfkShopURL(shopURL) || json.Unmarshal([]byte(raw), &items) != nil {
		return raw
	}
	filtered := items[:0]
	for _, item := range items {
		var menu struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(item, &menu) == nil && strings.TrimSuffix(strings.TrimSpace(menu.URL), "/") == shopURL {
			continue
		}
		filtered = append(filtered, item)
	}
	result, _ := json.Marshal(filtered)
	return string(result)
}

type catfkShop struct {
	client                        *http.Client
	url, token, category, visitor string
}

func newCatfkClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func (shop *catfkShop) post(ctx context.Context, endpoint string, payload any, data any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return errCatfkUpstream
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://catfk.com/shopApi/"+endpoint, bytes.NewReader(body))
	if err != nil {
		return errCatfkUpstream
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Referer", shop.url)
	request.Header.Set("Origin", "https://catfk.com")
	request.Header.Set("Visitorid", shop.visitor)
	response, err := shop.client.Do(request)
	if err != nil {
		return errCatfkUpstream
	}
	defer func() { _ = response.Body.Close() }()
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || response.StatusCode != http.StatusOK || len(raw) > limit || json.Unmarshal(raw, &envelope) != nil || envelope.Code == nil {
		return errCatfkUpstream
	}
	if paid, ok := data.(*bool); ok && endpoint == "Pay/query" {
		if *envelope.Code != 0 && *envelope.Code != 1 {
			return errCatfkUpstream
		}
		*paid = *envelope.Code == 1
		return nil
	}
	if *envelope.Code != 1 || json.Unmarshal(envelope.Data, data) != nil {
		return errCatfkUpstream
	}
	return nil
}

type CatfkProduct struct {
	Key     string      `json:"goods_key"`
	Name    string      `json:"name"`
	Price   json.Number `json:"price"`
	Stock   int         `json:"stock"`
	Minimum int         `json:"minimum"`
}

func (shop *catfkShop) products(ctx context.Context) ([]CatfkProduct, error) {
	categoryID := int64(0)
	if shop.category != "" {
		var categories []struct {
			ID json.Number `json:"id"`
		}
		params := map[string]any{"token": shop.token, "goods_type": "card", "category_key": shop.category}
		if err := shop.post(ctx, "Shop/categoryList", params, &categories); err != nil || len(categories) == 0 {
			return nil, errCatfkUpstream
		}
		var err error
		categoryID, err = categories[0].ID.Int64()
		if err != nil || categoryID <= 0 {
			return nil, errCatfkUpstream
		}
	}
	var result struct {
		List []struct {
			CatfkProduct
			Extend struct {
				Stock json.Number `json:"stock_count"`
				Limit json.Number `json:"limit_count"`
			} `json:"extend"`
		} `json:"list"`
	}
	params := map[string]any{"token": shop.token, "goods_type": "card", "category_id": categoryID, "keywords": "", "current": 1, "pageSize": 1000}
	if err := shop.post(ctx, "Shop/goodsList", params, &result); err != nil || result.List == nil {
		return nil, errCatfkUpstream
	}
	products := make([]CatfkProduct, 0, len(result.List))
	for _, item := range result.List {
		stock, err := item.Extend.Stock.Int64()
		minimum, _ := item.Extend.Limit.Int64()
		price, priceErr := item.Price.Float64()
		if err != nil || priceErr != nil || price < 0 || item.Key == "" || len(item.Key) > 128 {
			continue
		}
		item.Stock = max(0, int(stock))
		item.Minimum = max(1, int(minimum))
		products = append(products, item.CatfkProduct)
	}
	return products, nil
}

func (shop *catfkShop) alipay(ctx context.Context) (int64, error) {
	var channels []struct {
		ID      json.Number `json:"id"`
		Name    string      `json:"show_name"`
		PayType struct {
			Name string `json:"name"`
			Code string `json:"code"`
		} `json:"paytype"`
	}
	if err := shop.post(ctx, "Shop/getUserChannel", map[string]string{"token": shop.token}, &channels); err != nil {
		return 0, err
	}
	for _, channel := range channels {
		name := strings.ToLower(channel.Name + " " + channel.PayType.Name + " " + channel.PayType.Code)
		if strings.Contains(name, "支付宝") || strings.Contains(name, "alipay") {
			if id, err := channel.ID.Int64(); err == nil && id > 0 {
				return id, nil
			}
		}
	}
	return 0, errCatfkUpstream
}

type CatfkPayment struct {
	TradeNo string      `json:"trade_no"`
	PayURL  string      `json:"payurl,omitempty"`
	QRCode  string      `json:"qrcode,omitempty"`
	Total   json.Number `json:"total_amount"`
}

func (payment *CatfkPayment) validate() error {
	if !catfkTradePattern.MatchString(payment.TradeNo) {
		return errCatfkUpstream
	}
	if payment.PayURL != "" {
		parsed, err := url.Parse(payment.PayURL)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || strings.Contains(payment.PayURL, `\`) {
			return errCatfkUpstream
		}
	}
	amount, err := payment.Total.Float64()
	if err != nil || amount < 0 || len(payment.QRCode) > 2048 || (payment.PayURL == "" && payment.QRCode == "" && amount != 0) {
		return errCatfkUpstream
	}
	return nil
}

func (service *CatfkService) shopURL(ctx context.Context) string {
	settings, err := service.settings.settingRepo.GetMultiple(ctx, []string{SettingKeyCatfkEnabled, SettingKeyCatfkShopURL})
	if err != nil {
		return ""
	}
	return enabledCatfkShopURL(settings)
}

func (service *CatfkService) shop(ctx context.Context) (*catfkShop, error) {
	configured := service.shopURL(ctx)
	match := catfkShopPattern.FindStringSubmatch(configured)
	if match == nil {
		return nil, infraerrors.NotFound("CATFK_DISABLED", "Shop unavailable")
	}
	var visitor [12]byte
	if _, err := rand.Read(visitor[:]); err != nil {
		return nil, errCatfkUpstream
	}
	return &catfkShop{client: service.client, url: configured, token: match[1], category: match[2], visitor: hex.EncodeToString(visitor[:])}, nil
}
