package service

import (
	"net/url"
	"strings"
	"unicode"
)

// Browser navigation only. Never probes the destination or transfers credentials.
func NormalizeChannelRechargeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 2048 || strings.ContainsAny(raw, "\\?#") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", ErrUpstreamChannelValidation
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return "", ErrUpstreamChannelValidation
	}
	return u.String(), nil
}
