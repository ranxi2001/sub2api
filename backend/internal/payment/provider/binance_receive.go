package provider

import (
	"net/url"
	"strings"
)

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
