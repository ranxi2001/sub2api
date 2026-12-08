package provider

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

const binanceReceiveAPI = "https://bpay.binanceapi.com/binancepay/openapi/user/c2c/createReceive"

// Binance's official payment-assistant receive.py supplies this request contract.
// This creates a receive request only; no transfer or debit endpoint is used.
func (b *BinancePay) createReceive(ctx context.Context, amount, orderID string) (string, error) {
	value, err := decimal.NewFromString(amount)
	if orderID == "" || err != nil || !value.IsPositive() || !value.Equal(value.Truncate(2)) {
		return "", fmt.Errorf("invalid binance receive amount")
	}
	body, err := json.Marshal(map[string]string{"currency": "USDT", "amount": value.StringFixed(2), "description": orderID})
	if err != nil {
		return "", err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	nonce, timestamp := hex.EncodeToString(random[:]), strconv.FormatInt(time.Now().UnixMilli(), 10)
	mac := hmac.New(sha512.New, []byte(b.paySecret))
	_, _ = mac.Write([]byte(timestamp + "\n" + nonce + "\n" + string(body) + "\n"))
	endpoint := binanceReceiveAPI
	if b.receiveAPI != "" {
		endpoint = b.receiveAPI
	} // package-test injection only
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("binance receive request could not be created")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("BinancePay-Timestamp", timestamp)
	req.Header.Set("BinancePay-Nonce", nonce)
	req.Header.Set("BinancePay-Certificate-SN", b.payKey)
	req.Header.Set("BinancePay-Signature", strings.ToUpper(hex.EncodeToString(mac.Sum(nil))))
	resp, err := b.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("binance receive request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("binance receive HTTP status %d", resp.StatusCode)
	}
	var result struct {
		Status string `json:"status"`
		Code   string `json:"code"`
		Data   struct {
			ShareLink string          `json:"shareLink"`
			Currency  string          `json:"currency"`
			Amount    json.RawMessage `json:"amount"`
		} `json:"data"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("invalid binance receive response")
	}
	if result.Status != "SUCCESS" || result.Code != "000000" {
		return "", fmt.Errorf("binance receive request rejected")
	}
	if result.Data.Currency != "USDT" {
		return "", fmt.Errorf("binance receive currency mismatch")
	}
	actual, err := decimal.NewFromString(strings.Trim(string(result.Data.Amount), "\""))
	if err != nil || !actual.Equal(value) {
		return "", fmt.Errorf("binance receive amount mismatch")
	}
	if !ValidBinanceReceiveLink(result.Data.ShareLink) {
		return "", fmt.Errorf("invalid binance receive link")
	}
	return result.Data.ShareLink, nil
}

// Store and render the official response as-is. Never synthesize UID/amount
// parameters in a short link or use a non-Binance redirect target.
func ValidBinanceReceiveLink(raw string) bool {
	if len(raw) > 2048 || strings.TrimSpace(raw) != raw {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "app.binance.com" && strings.HasPrefix(u.Path, "/uni-qr/") && len(strings.TrimPrefix(u.Path, "/uni-qr/")) > 0
}
