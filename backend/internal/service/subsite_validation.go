package service

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/util/textsanitize"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	_ "golang.org/x/image/webp"
	"golang.org/x/net/idna"
	"net"
	"net/netip"
	"net/url"
	"path"
	"strconv"
)

var ErrSubsiteDomainInvalid = teamInvalidInput("invalid public domain")
var ErrSubsiteBrandURLInvalid = teamInvalidInput("invalid public branding URL")

func StripHostPort(rawHost string) (string, bool) {
	if hasUnsafeSubsiteChars(rawHost) {
		return "", false
	}
	rawHost = strings.TrimSpace(rawHost)
	if rawHost == "" || len(rawHost) > 300 {
		return "", false
	}
	if strings.ContainsAny(rawHost, " \t/@?#") {
		return "", false
	}
	// Reject bracketed IPv6 literals directly.
	if strings.HasPrefix(rawHost, "[") {
		return "", false
	}
	if strings.Contains(rawHost, ":") {
		host, portStr, err := net.SplitHostPort(rawHost)
		if err != nil || host == "" {
			return "", false
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			return "", false
		}
		return host, true
	}
	return rawHost, true
}
func NormalizeSubsiteDomain(raw string) (string, error) {
	if hasUnsafeSubsiteChars(raw) {
		return "", ErrSubsiteDomainInvalid
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrSubsiteDomainInvalid
	}
	if strings.ContainsAny(trimmed, " \t:/?#@*\\[]%") {
		return "", ErrSubsiteDomainInvalid
	}
	// Reject trailing or leading dots after allowing a single DNS FQDN trailing dot.
	trimmed = strings.TrimSuffix(trimmed, ".")
	if trimmed == "" || strings.HasPrefix(trimmed, ".") || strings.HasSuffix(trimmed, ".") || strings.Contains(trimmed, "..") {
		return "", ErrSubsiteDomainInvalid
	}

	ascii, err := idna.Lookup.ToASCII(trimmed)
	if err != nil {
		return "", ErrSubsiteDomainInvalid
	}
	ascii = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(ascii), "."))
	if ascii == "" || len(ascii) > 253 {
		return "", ErrSubsiteDomainInvalid
	}

	// Reject any canonical IP literal (IPv4 or IPv6) or non-canonical IPv4 shorthand/hex/octal/integer.
	if _, err := netip.ParseAddr(ascii); err == nil {
		return "", ErrSubsiteDomainInvalid
	}
	if net.ParseIP(ascii) != nil || looksLikeNonCanonicalIPv4(ascii) {
		return "", ErrSubsiteDomainInvalid
	}

	if ascii == "localhost" ||
		strings.HasSuffix(ascii, ".localhost") ||
		strings.HasSuffix(ascii, ".local") ||
		strings.HasSuffix(ascii, ".internal") ||
		strings.HasSuffix(ascii, ".invalid") ||
		strings.HasSuffix(ascii, ".arpa") {
		return "", ErrSubsiteDomainInvalid
	}

	labels := strings.Split(ascii, ".")
	if len(labels) < 2 {
		return "", ErrSubsiteDomainInvalid
	}
	// TLD must not be all-numeric (blocks 127.1, 10.0.0.1, etc.) and must be >= 2 chars.
	tld := labels[len(labels)-1]
	if len(tld) < 2 || isAllASCIIHexOrDigits(tld, true) {
		return "", ErrSubsiteDomainInvalid
	}

	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return "", ErrSubsiteDomainInvalid
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrSubsiteDomainInvalid
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return "", ErrSubsiteDomainInvalid
			}
		}
	}

	return ascii, nil
}
func SanitizeSubsiteBrandURL(raw string, imageOnly bool) (string, error) {
	if hasUnsafeSubsiteChars(raw) {
		return "", ErrSubsiteBrandURLInvalid
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 512 || strings.ContainsAny(trimmed, " \t\\") {
		return "", ErrSubsiteBrandURLInvalid
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil || parsed.Opaque != "" {
		return "", ErrSubsiteBrandURLInvalid
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return "", ErrSubsiteBrandURLInvalid
	}
	if hasUnsafeSubsiteChars(parsed.Path) || hasUnsafeSubsiteChars(parsed.RawQuery) || hasUnsafeSubsiteChars(parsed.Fragment) {
		return "", ErrSubsiteBrandURLInvalid
	}
	if parsed.RawPath != "" {
		unescapedPath, unescErr := url.PathUnescape(parsed.RawPath)
		if unescErr != nil || hasUnsafeSubsiteChars(unescapedPath) {
			return "", ErrSubsiteBrandURLInvalid
		}
	}
	if parsed.RawQuery != "" {
		unescapedQuery, unescErr := url.QueryUnescape(parsed.RawQuery)
		if unescErr != nil || hasUnsafeSubsiteChars(unescapedQuery) {
			return "", ErrSubsiteBrandURLInvalid
		}
	}
	if parsed.RawFragment != "" {
		unescapedFrag, unescErr := url.PathUnescape(parsed.RawFragment)
		if unescErr != nil || hasUnsafeSubsiteChars(unescapedFrag) {
			return "", ErrSubsiteBrandURLInvalid
		}
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(parsed.Hostname()), "."))
	if host == "" || looksLikeNonCanonicalIPv4(host) {
		return "", ErrSubsiteBrandURLInvalid
	}
	if _, err := urlvalidator.ValidateHTTPSURL(trimmed, urlvalidator.ValidationOptions{AllowPrivate: false}); err != nil {
		return "", ErrSubsiteBrandURLInvalid
	}

	lowerFull := strings.ToLower(trimmed)
	if strings.Contains(lowerFull, "image/svg") || strings.Contains(strings.ToLower(parsed.Path), "image/svg") {
		return "", ErrSubsiteBrandURLInvalid
	}
	for _, seg := range strings.Split(parsed.Path, "/") {
		if semi := strings.IndexByte(seg, ';'); semi >= 0 {
			seg = seg[:semi]
		}
		segLower := strings.ToLower(strings.TrimSpace(seg))
		if strings.HasSuffix(segLower, ".svg") || strings.HasSuffix(segLower, ".svgz") {
			return "", ErrSubsiteBrandURLInvalid
		}
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(parsed.Path)))
	if ext == ".svg" || ext == ".svgz" {
		return "", ErrSubsiteBrandURLInvalid
	}
	for k, vals := range parsed.Query() {
		if hasUnsafeSubsiteChars(k) {
			return "", ErrSubsiteBrandURLInvalid
		}
		for _, v := range vals {
			if hasUnsafeSubsiteChars(v) {
				return "", ErrSubsiteBrandURLInvalid
			}
			if imageOnly {
				// Reject SVG even if disguised inside query parameters (e.g. ?format=svg).
				lv := strings.ToLower(strings.TrimSpace(v))
				if lv == "svg" || lv == "svgz" || strings.Contains(lv, "image/svg") || strings.HasSuffix(lv, ".svg") || strings.HasSuffix(lv, ".svgz") {
					return "", ErrSubsiteBrandURLInvalid
				}
			}
		}
	}

	return trimmed, nil
}
func SanitizeSubsitePlainText(raw string, maxRunes int) string {
	return textsanitize.PlainTextMax(raw, maxRunes)
}
func hasUnsafeSubsiteChars(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return true
		}
	}
	return false
}
func looksLikeNonCanonicalIPv4(host string) bool {
	parts := strings.Split(host, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		if strings.HasPrefix(p, "0x") || strings.HasPrefix(p, "0X") {
			if len(p) <= 2 || !isAllASCIIHexOrDigits(p[2:], false) {
				return false
			}
			continue
		}
		if !isAllASCIIHexOrDigits(p, true) {
			return false
		}
	}
	return true
}
func isAllASCIIHexOrDigits(s string, digitsOnly bool) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			continue
		}
		if !digitsOnly && ((c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			continue
		}
		return false
	}
	return true
}

// Subsite logo upload limits, aligned with the opening-page reference:
// PNG/JPEG/GIF/WebP, at most 300 KB, at most 2048x2048 pixels.
const (
	SubsiteLogoMaxBytes     = 300 * 1024
	SubsiteLogoMaxDimension = 2048
)

// ValidateSubsiteLogoValue accepts either an HTTPS logo URL (the historical
// form, kept for existing sites) or an uploaded image carried as a data URL —
// the same storage pattern the main site logo uses. Data URLs are strictly
// validated: allow-listed raster formats only, a decoded-size cap and a real
// image-header dimension check, so the value can never smuggle markup or an
// oversized payload into the branding payload.
func ValidateSubsiteLogoValue(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		return validateSubsiteLogoDataURL(trimmed)
	}
	return SanitizeSubsiteBrandURL(trimmed, true)
}

func validateSubsiteLogoDataURL(raw string) (string, error) {
	rest := raw[len("data:"):]
	meta, payload, ok := strings.Cut(rest, ",")
	if !ok || !strings.HasSuffix(strings.ToLower(meta), ";base64") {
		return "", ErrSubsiteBrandURLInvalid
	}
	format := ""
	switch strings.ToLower(strings.TrimSuffix(meta, ";base64")) {
	case "image/png":
		format = "png"
	case "image/jpeg":
		format = "jpeg"
	case "image/gif":
		format = "gif"
	case "image/webp":
		format = "webp"
	default:
		return "", ErrSubsiteBrandURLInvalid
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(payload))
	if err != nil || len(decoded) == 0 || len(decoded) > SubsiteLogoMaxBytes {
		return "", ErrSubsiteBrandURLInvalid
	}
	cfg, detected, err := image.DecodeConfig(bytes.NewReader(decoded))
	if err != nil || detected != format {
		return "", ErrSubsiteBrandURLInvalid
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > SubsiteLogoMaxDimension || cfg.Height > SubsiteLogoMaxDimension {
		return "", ErrSubsiteBrandURLInvalid
	}
	return "data:" + meta + "," + payload, nil
}
