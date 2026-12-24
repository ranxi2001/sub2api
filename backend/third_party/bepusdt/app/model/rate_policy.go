package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"github.com/spf13/cast"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	RateSourceCoinGecko = "coingecko"
	RateSourceBinance   = "binance_c2c"
	RateSourceC2CDual   = "c2c_dual"
	RateSourceManual    = "manual"
	ratePolicyPrefix    = "rate_policy_"
)

// RatePolicy is scoped to one crypto/fiat pair; adjustment is an absolute fiat
// amount per coin, not a percentage or the site's balance recharge multiplier.
type RatePolicy struct {
	Crypto     string `json:"crypto"`
	Fiat       string `json:"fiat"`
	Source     string `json:"source"`
	Adjustment string `json:"adjustment"`
	FixedRate  string `json:"fixed_rate"`
	TradeType  string `json:"trade_type"`
}

type RatePolicyView struct {
	RatePolicy
	BaseRate      string `json:"base_rate"`
	EffectiveRate string `json:"effective_rate"`
	QuotedAt      string `json:"quoted_at"`
	Error         string `json:"error,omitempty"`
}

var rateSyncMu sync.Mutex
var rateLastAttempt = make(map[string]time.Time) // guarded by rateSyncMu

func ratePolicyKey(crypto, fiat string) ConfKey {
	return ConfKey(ratePolicyPrefix + crypto + "_" + fiat)
}

func validateRateDecimal(value string, positive bool) (decimal.Decimal, error) {
	if len(value) == 0 || len(value) > 32 {
		return decimal.Zero, errors.New("invalid exchange rate decimal")
	}
	// Bound exponent and precision before arithmetic; avoid huge decimal shifts.
	for i, c := range value {
		if (c < '0' || c > '9') && c != '.' && !(i == 0 && (c == '-' || c == '+')) {
			return decimal.Zero, errors.New("use a plain decimal exchange rate")
		}
	}
	n, err := decimal.NewFromString(value)
	if err != nil || n.Exponent() < -8 || n.Abs().GreaterThan(decimal.NewFromInt(1000000000)) || (positive && !n.IsPositive()) {
		return decimal.Zero, errors.New("exchange rate must be positive and at most 1000000000, with up to 8 decimal places")
	}
	return n, nil
}

func normalizeRatePolicy(p RatePolicy) (RatePolicy, error) {
	if _, ok := GetSupportCrypto()[Crypto(p.Crypto)]; !ok {
		return p, errors.New("unsupported cryptocurrency")
	}
	if _, ok := GetSupportFiat()[Fiat(p.Fiat)]; !ok {
		return p, errors.New("unsupported fiat")
	}
	if p.Adjustment == "" {
		p.Adjustment = "0"
	}
	switch p.Source {
	case RateSourceCoinGecko, RateSourceBinance, RateSourceC2CDual:
		n, err := validateRateDecimal(p.Adjustment, false)
		if err != nil {
			return p, err
		}
		p.Adjustment = n.String()
		p.FixedRate = ""
		if p.Source == RateSourceBinance || p.Source == RateSourceC2CDual {
			if p.TradeType != "BUY" && p.TradeType != "SELL" {
				return p, errors.New("Binance C2C direction must be BUY or SELL")
			}
		} else {
			p.TradeType = ""
		}
	case RateSourceManual:
		n, err := validateRateDecimal(p.FixedRate, true)
		if err != nil {
			return p, err
		}
		p.FixedRate = n.String()
		p.Adjustment = "0"
		p.TradeType = ""
	default:
		return p, errors.New("unsupported exchange rate source")
	}
	return p, nil
}

func LoadRatePolicy(ctx context.Context, crypto, fiat string) (RatePolicy, bool, error) {
	p := RatePolicy{Crypto: crypto, Fiat: fiat, Source: RateSourceCoinGecko, Adjustment: "0"}
	var row Conf
	err := Db.WithContext(ctx).Where("k = ?", ratePolicyKey(crypto, fiat)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	if err := json.Unmarshal([]byte(row.V), &p); err != nil {
		return p, true, errors.New("invalid stored exchange rate policy")
	}
	if p.Crypto != crypto || p.Fiat != fiat {
		return p, true, errors.New("exchange rate policy pair mismatch")
	}
	p, err = normalizeRatePolicy(p)
	return p, true, err
}

func SaveRatePolicy(ctx context.Context, policy RatePolicy) error {
	p, err := normalizeRatePolicy(policy)
	if err != nil {
		return err
	}
	// Reject a known non-positive result. With no quote yet, persist the selected
	// source but fail new orders until that exact source has a valid quotation.
	if p.Source != RateSourceManual {
		if quote, err := latestPolicyQuote(ctx, p); err == nil {
			if _, err := adjustedRate(p, quote); err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	value, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return Db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "k"}}, DoUpdates: clause.AssignmentColumns([]string{"v"})}).Create(&Conf{K: ratePolicyKey(p.Crypto, p.Fiat), V: string(value)}).Error
}

func quoteSource(p RatePolicy) string {
	if p.Source == RateSourceBinance || p.Source == RateSourceC2CDual {
		return p.Source + ":" + p.TradeType
	}
	return RateSourceCoinGecko
}

func trimmedMeanC2C(prices []decimal.Decimal) (decimal.Decimal, error) {
	valid := make([]decimal.Decimal, 0, len(prices))
	for _, price := range prices {
		if price.IsPositive() {
			valid = append(valid, price)
		}
	}
	if len(valid) == 0 {
		return decimal.Zero, errors.New("C2C returned no valid prices")
	}
	sort.Slice(valid, func(i, j int) bool { return valid[i].GreaterThan(valid[j]) })
	if len(valid) > 5 {
		valid = valid[:5]
	}
	if len(valid) >= 3 {
		valid = valid[1 : len(valid)-1]
	}
	total := decimal.Zero
	for _, price := range valid {
		total = total.Add(price)
	}
	average := total.Div(decimal.NewFromInt(int64(len(valid)))).Round(4)
	if !average.IsPositive() {
		return decimal.Zero, errors.New("C2C returned no positive average price")
	}
	return average, nil
}

func fetchOKXC2CBookRate(ctx context.Context, p RatePolicy) (string, error) {
	side, book := "buy", "buy"
	if p.TradeType == "BUY" {
		side, book = "sell", "sell"
	}
	values := url.Values{
		"quoteCurrency": {strings.ToLower(p.Fiat)}, "baseCurrency": {strings.ToLower(p.Crypto)}, "side": {side},
		"paymentMethod": {"all"}, "userType": {"all"}, "showTrade": {"false"}, "receivingAds": {"false"},
		"showFollow": {"false"}, "showAlreadyTraded": {"false"}, "isAbleFilter": {"false"},
	}
	endpoint := "https://www.okx.com/v3/c2c/tradingOrders/books?" + values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("OKX C2C request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("OKX C2C HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil {
		return "", err
	}
	if len(body) > 1<<20 {
		return "", errors.New("OKX C2C response too large")
	}
	var result struct {
		Code string `json:"code"`
		Data map[string][]struct {
			Price string `json:"price"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("invalid OKX C2C JSON: %w", err)
	}
	if result.Code != "0" {
		return "", errors.New("OKX C2C rejected the quotation request")
	}
	prices := make([]decimal.Decimal, 0, len(result.Data[book]))
	for _, item := range result.Data[book] {
		price, err := validateRateDecimal(item.Price, true)
		if err == nil {
			prices = append(prices, price)
		}
	}
	average, err := trimmedMeanC2C(prices)
	if err != nil {
		return "", err
	}
	return average.String(), nil
}

func fetchBinanceC2CBookRate(ctx context.Context, p RatePolicy) (string, error) {
	body, err := json.Marshal(map[string]any{
		"fiat": p.Fiat, "page": 1, "rows": 20, "tradeType": p.TradeType, "asset": p.Crypto,
		"countries": []string{}, "proMerchantAds": false, "shieldMerchantAds": false,
		"publisherType": nil, "payTypes": []string{},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://p2p.binance.com/bapi/c2c/v2/friendly/c2c/adv/search", strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Binance C2C request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Binance C2C HTTP %d", resp.StatusCode)
	}
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil {
		return "", err
	}
	if len(responseBody) > 1<<20 {
		return "", errors.New("Binance C2C response too large")
	}
	var result struct {
		Success bool `json:"success"`
		Code    string `json:"code"`
		Data    []struct {
			Adv struct {
				Price      string `json:"price"`
				IsTradable *bool  `json:"isTradable"`
			} `json:"adv"`
		} `json:"data"`
	}
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return "", fmt.Errorf("invalid Binance C2C JSON: %w", err)
	}
	if !result.Success || (result.Code != "000000" && result.Code != "0") {
		return "", errors.New("Binance C2C rejected the quotation request")
	}
	prices := make([]decimal.Decimal, 0, len(result.Data))
	for _, item := range result.Data {
		if item.Adv.IsTradable != nil && !*item.Adv.IsTradable {
			continue
		}
		price, err := validateRateDecimal(item.Adv.Price, true)
		if err == nil {
			prices = append(prices, price)
		}
	}
	average, err := trimmedMeanC2C(prices)
	if err != nil {
		return "", err
	}
	return average.String(), nil
}

func latestPolicyQuote(ctx context.Context, p RatePolicy) (Rate, error) {
	var r Rate
	q := Db.WithContext(ctx).Where("crypto = ? AND fiat = ?", p.Crypto, p.Fiat)
	if p.Source == RateSourceCoinGecko {
		q = q.Where("source = ? OR source = '' OR source IS NULL", RateSourceCoinGecko)
	} else {
		q = q.Where("source = ?", quoteSource(p))
	}
	err := q.Order("created_at DESC, id DESC").First(&r).Error
	return r, err
}

func adjustedRate(p RatePolicy, r Rate) (decimal.Decimal, error) {
	raw := r.BaseRate
	if raw == "" {
		raw = decimal.NewFromFloat(r.RawRate).String()
	}
	base, err := validateRateDecimal(raw, true)
	if err != nil {
		return decimal.Zero, err
	}
	adjustment, err := validateRateDecimal(p.Adjustment, false)
	if err != nil {
		return decimal.Zero, err
	}
	return validateRateDecimal(base.Add(adjustment).String(), true)
}

func resolvePolicyRate(ctx context.Context, p RatePolicy) (decimal.Decimal, Rate, error) {
	if p.Source == RateSourceManual {
		n, err := validateRateDecimal(p.FixedRate, true)
		return n, Rate{}, err
	}
	r, err := latestPolicyQuote(ctx, p)
	if err != nil {
		return decimal.Zero, r, fmt.Errorf("no quote for %s %s/%s; synchronize the selected source: %w", p.Source, p.Crypto, p.Fiat, err)
	}
	interval := cast.ToInt64(GetC(RateSyncInterval))
	if interval < 60 {
		interval = 3600
	}
	if r.CreatedAt == nil || time.Since(r.CreatedAt.Time()) > time.Duration(interval*3)*time.Second {
		return decimal.Zero, r, errors.New("selected exchange rate quote is stale; synchronize or lock a manual rate")
	}
	n, err := adjustedRate(p, r)
	return n, r, err
}

func RatePolicyViews(ctx context.Context) ([]RatePolicyView, error) {
	var pairs []struct {
		Crypto string
		Fiat   string
	}
	if err := Db.WithContext(ctx).Model(&Rate{}).Distinct("crypto", "fiat").Scan(&pairs).Error; err != nil {
		return nil, err
	}
	var rows []Conf
	if err := Db.WithContext(ctx).Where("k LIKE ?", ratePolicyPrefix+"%").Find(&rows).Error; err != nil {
		return nil, err
	}
	keys := make(map[string]RatePolicy)
	for _, pair := range pairs {
		keys[pair.Crypto+":"+pair.Fiat] = RatePolicy{Crypto: pair.Crypto, Fiat: pair.Fiat}
	}
	for _, row := range rows {
		var p RatePolicy
		if err := json.Unmarshal([]byte(row.V), &p); err != nil {
			return nil, err
		}
		keys[p.Crypto+":"+p.Fiat] = p
	}
	views := make([]RatePolicyView, 0, len(keys))
	for _, pair := range keys {
		p, configured, err := LoadRatePolicy(ctx, pair.Crypto, pair.Fiat)
		if err != nil {
			return nil, err
		}
		v := RatePolicyView{RatePolicy: p}
		if configured {
			n, quote, err := resolvePolicyRate(ctx, p)
			if quote.ID != 0 {
				v.BaseRate = quote.BaseRate
				if v.BaseRate == "" {
					v.BaseRate = decimal.NewFromFloat(quote.RawRate).String()
				}
				if quote.CreatedAt != nil {
					v.QuotedAt = quote.CreatedAt.Time().UTC().Format(time.RFC3339)
				}
			}
			if p.Source == RateSourceManual {
				v.BaseRate = p.FixedRate
			}
			if err != nil {
				v.Error = err.Error()
			} else {
				v.EffectiveRate = n.String()
			}
		} else {
			quote, err := latestPolicyQuote(ctx, p)
			if err != nil {
				v.Error = err.Error()
			} else {
				v.BaseRate = decimal.NewFromFloat(quote.RawRate).String()
				v.EffectiveRate = quote.Rate
				if quote.CreatedAt != nil {
					v.QuotedAt = quote.CreatedAt.Time().UTC().Format(time.RFC3339)
				}
			}
		}
		views = append(views, v)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Crypto+views[i].Fiat < views[j].Crypto+views[j].Fiat })
	return views, nil
}

// Binance's public agent API exposes a C2C quotation, not a USD FX rate.
// No wallet, private account API or credentials are involved.
func fetchBinanceQuote(ctx context.Context, p RatePolicy) (string, error) {
	values := url.Values{"asset": {p.Crypto}, "fiat": {p.Fiat}, "tradeType": {p.TradeType}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.binance.com/bapi/c2c/v1/public/c2c/agent/quote-price?"+values.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "binance-wallet/1.0.0 (Skill)")
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Binance C2C request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Binance C2C HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil {
		return "", err
	}
	if len(body) > 65536 {
		return "", errors.New("Binance C2C response too large")
	}
	if !gjson.ValidBytes(body) {
		return "", errors.New("invalid Binance C2C JSON")
	}
	data := gjson.ParseBytes(body)
	if data.Get("code").String() != "000000" || (data.Get("success").Exists() && !data.Get("success").Bool()) {
		return "", errors.New("Binance C2C rejected the quotation request")
	}
	if data.Get("data.asset").String() != p.Crypto || data.Get("data.fiat").String() != p.Fiat {
		return "", errors.New("Binance C2C quote pair mismatch")
	}
	price, err := validateRateDecimal(data.Get("data.price").String(), true)
	if err != nil {
		return "", errors.New("Binance C2C returned no valid price")
	}
	return price.String(), nil
}

// Each source has its own freshness check: a successful CoinGecko sync must not
// postpone a failed Binance source, and a manual rate never drives the timer.
func SyncRateSources(ctx context.Context, force bool) error {
	if !rateSyncMu.TryLock() {
		return errors.New("exchange rate synchronization already running")
	}
	defer rateSyncMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	canAttempt := func(key string) bool {
		if !force && time.Since(rateLastAttempt[key]) < time.Minute {
			return false
		}
		rateLastAttempt[key] = time.Now()
		return true
	}
	interval := cast.ToInt64(GetC(RateSyncInterval))
	if interval < 60 {
		interval = 3600
	}
	due := func(r Rate) bool {
		return force || r.ID == 0 || r.CreatedAt == nil || time.Since(r.CreatedAt.Time()) >= time.Duration(interval)*time.Second
	}
	var failures []error
	var last Rate
	if err := Db.WithContext(ctx).Where("source = ? OR source = '' OR source IS NULL", RateSourceCoinGecko).Order("id DESC").First(&last).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if due(last) && canAttempt(RateSourceCoinGecko) {
		if err := CoingeckoRateContext(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	var policies []Conf
	if err := Db.WithContext(ctx).Where("k LIKE ?", ratePolicyPrefix+"%").Find(&policies).Error; err != nil {
		return err
	}
	for _, row := range policies {
		if err := ctx.Err(); err != nil {
			return err
		}
		var p RatePolicy
		if err := json.Unmarshal([]byte(row.V), &p); err != nil {
			failures = append(failures, err)
			continue
		}
		if p.Source != RateSourceBinance && p.Source != RateSourceC2CDual {
			continue
		}
		p, err := normalizeRatePolicy(p)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		last, err := latestPolicyQuote(ctx, p)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			failures = append(failures, err)
			continue
		}
		if !due(last) || !canAttempt(quoteSource(p)+":"+p.Crypto+":"+p.Fiat) {
			continue
		}
		var raw string
		err = nil
		if p.Source == RateSourceBinance {
			raw, err = fetchBinanceQuote(ctx, p)
		} else {
			okxRaw, okxErr := fetchOKXC2CBookRate(ctx, p)
			binanceRaw, binanceErr := fetchBinanceC2CBookRate(ctx, p)
			switch {
			case okxErr == nil && binanceErr == nil:
				okxPrice := decimal.RequireFromString(okxRaw)
				binancePrice := decimal.RequireFromString(binanceRaw)
				raw = okxPrice.Add(binancePrice).Div(decimal.NewFromInt(2)).Round(4).String()
			case okxErr == nil:
				raw = okxRaw
			case binanceErr == nil:
				raw = binanceRaw
			default:
				err = errors.Join(fmt.Errorf("OKX: %w", okxErr), fmt.Errorf("Binance: %w", binanceErr))
			}
		}
		if err == nil {
			n := decimal.RequireFromString(raw)
			f, _ := n.Float64()
			r := Rate{Crypto: p.Crypto, Fiat: p.Fiat, Rate: raw, RawRate: f, BaseRate: raw, Source: quoteSource(p)}
			// Persist a valid source quote even when the configured adjustment makes
			// its result invalid. New orders must fail, not reuse an older price.
			err = Db.WithContext(ctx).Create(&r).Error
			if err == nil {
				_, err = adjustedRate(p, r)
			}
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s/%s %s: %w", p.Crypto, p.Fiat, p.Source, err))
		}
	}
	return errors.Join(failures...)
}

// policyConfigured distinguishes old installations from a deliberate CoinGecko
// policy with an adjustment of zero, preserving legacy floating syntax.
func policyOrderRate(token Crypto, fiat Fiat) (decimal.Decimal, bool, error) {
	p, configured, err := LoadRatePolicy(context.Background(), string(token), string(fiat))
	if err != nil {
		return decimal.Zero, true, err
	}
	if !configured {
		return decimal.Zero, false, nil
	}
	n, _, err := resolvePolicyRate(context.Background(), p)
	return n, true, err
}

// Normalize whitespace at the API boundary; never treat an unknown source as FX.
func CleanRatePolicy(p RatePolicy) RatePolicy {
	p.Source = strings.TrimSpace(p.Source)
	p.FixedRate = strings.TrimSpace(p.FixedRate)
	p.Adjustment = strings.TrimSpace(p.Adjustment)
	return p
}
