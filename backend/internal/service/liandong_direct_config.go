package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
)

const (
	liandongDefaultDisplayName = "链动小铺（微信支付）"
	liandongNativeChannelCode  = "WeixinNative"
	liandongMaxGoodsMappings   = 32
)

var (
	liandongShopPathPattern = regexp.MustCompile(`^/shop/([A-Za-z0-9_-]{1,128})(?:/([A-Za-z0-9_-]{1,128}))?$`)
	liandongGoodsKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	liandongQRPattern       = regexp.MustCompile(`^weixin://wxpay/bizpayurl[?]pr=[A-Za-z0-9_-]{4,180}$`)
	liandongCouponPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{3,64}$`)

	errLDOffline          = infraerrors.ServiceUnavailable("LIANDONG_OFFLINE", "Liandong WeChat payment channel is unavailable")
	errLDInvalid          = infraerrors.Conflict("LIANDONG_MISMATCH", "Order or receipt mismatch")
	errLDWaiting          = infraerrors.Conflict("LIANDONG_WAITING", "Order pending confirmation. Retry the same amount.")
	errLDChallenge        = infraerrors.ServiceUnavailable("LIANDONG_CHALLENGE", "Liandong storefront or merchant backend requires interactive verification")
	errLDAuthExpired      = infraerrors.ServiceUnavailable("LIANDONG_AUTH_EXPIRED", "Liandong merchant login token is missing or expired")
	errLDProxyUnavailable = infraerrors.ServiceUnavailable("LIANDONG_PROXY_UNAVAILABLE", "Configured Liandong proxy is unavailable")
)

// LiandongGoodsMapping binds a Liandong card goods_key to a recharge face value (in site credit units).
type LiandongGoodsMapping struct {
	GoodsKey string `json:"goods_key"`
	Face     int    `json:"face"`
}

// LiandongDirectConfig holds the resolved runtime configuration for direct server-to-Liandong access.
type LiandongDirectConfig struct {
	Enabled        bool
	DisplayName    string
	ShopURL        string
	Origin         string
	ShopToken      string
	Category       string
	MerchantToken  string
	MerchantCookie string
	ProxyID        int64
	ProxyURL       string
	SyncPricing    bool
	GoodsMap       []LiandongGoodsMapping
}

// LiandongCatalog is returned to the recharge page with currently available faces and CNY fen prices.
type LiandongCatalog struct {
	Channel string      `json:"channel,omitempty"`
	Name    string      `json:"display_name"`
	Faces   []int       `json:"faces"`
	Prices  map[int]int `json:"prices,omitempty"`
	Fee     int         `json:"fee_rate"`
}

// LiandongShopProduct describes a card product discovered on the configured Liandong storefront.
type LiandongShopProduct struct {
	GoodsKey      string `json:"goods_key"`
	Name          string `json:"name"`
	Price         string `json:"price"`
	Stock         int    `json:"stock"`
	Minimum       int    `json:"minimum"`
	ContactFormat string `json:"contact_format"`
	SuggestedFace int    `json:"suggested_face,omitempty"`
}

// LiandongProbeOverride lets the admin test unsaved settings before persisting them.
type LiandongProbeOverride struct {
	ShopURL             *string                `json:"shop_url,omitempty"`
	MerchantToken       *string                `json:"merchant_token,omitempty"`
	ClearMerchantToken  bool                   `json:"clear_merchant_token,omitempty"`
	MerchantCookie      *string                `json:"merchant_cookie,omitempty"`
	ClearMerchantCookie bool                   `json:"clear_merchant_cookie,omitempty"`
	ProxyID             *int64                 `json:"proxy_id,omitempty"`
	ProxyURL            *string                `json:"proxy_url,omitempty"`
	GoodsMap            []LiandongGoodsMapping `json:"goods_map,omitempty"`
	GoodsMapProvided    bool                   `json:"goods_map_provided,omitempty"`
	SyncPricing         *bool                  `json:"sync_pricing,omitempty"`
}

// LiandongProbeResult reports real-time proxy, storefront, and merchant-backend diagnostics to the admin UI.
type LiandongProbeResult struct {
	OK              bool                  `json:"ok"`
	Status          string                `json:"status"`
	Message         string                `json:"message"`
	ProxyMode       string                `json:"proxy_mode"`
	ProxySummary    string                `json:"proxy_summary"`
	MerchantReady   bool                  `json:"merchant_ready"`
	MerchantUser    string                `json:"merchant_user,omitempty"`
	DefaultFeePayer *int                  `json:"default_fee_payer,omitempty"`
	ChannelID       int64                 `json:"channel_id,omitempty"`
	ChannelRate     int                   `json:"channel_rate"`
	FeeRate         int                   `json:"fee_rate"`
	Faces           []int                 `json:"faces"`
	Prices          map[int]int           `json:"prices,omitempty"`
	ShopProducts    []LiandongShopProduct `json:"shop_products,omitempty"`
	CheckedAt       time.Time             `json:"checked_at"`
}

// ParseLiandongShopURL validates and parses a Liandong storefront URL.
// Only https://<public-host>/shop/<token>[/<category>] is allowed (no userinfo, query, or fragment).
func ParseLiandongShopURL(raw string) (canonical, origin, token, category string, err error) {
	trimmed := strings.TrimSuffix(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", "", "", "", fmt.Errorf("empty liandong shop URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawPath != "" || strings.ContainsAny(trimmed, "?#") || strings.HasSuffix(u.Host, ":") {
		return "", "", "", "", fmt.Errorf("liandong shop URL must be https://<host>/shop/<token>")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || strings.Contains(host, "%") || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", "", "", "", fmt.Errorf("liandong shop host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicLiandongIP(ip) {
		return "", "", "", "", fmt.Errorf("liandong shop IP is not allowed")
	}
	if port := u.Port(); port != "" && port != "443" {
		return "", "", "", "", fmt.Errorf("liandong shop URL must use default HTTPS port")
	}
	m := liandongShopPathPattern.FindStringSubmatch(u.Path)
	if m == nil {
		return "", "", "", "", fmt.Errorf("liandong shop URL path must match /shop/<token> or /shop/<token>/<category>")
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	origin = "https://" + host
	token = m[1]
	category = m[2]
	if category != "" {
		canonical = origin + "/shop/" + token + "/" + category
	} else {
		canonical = origin + "/shop/" + token
	}
	return canonical, origin, token, category, nil
}

func isPublicLiandongIP(ip net.IP) bool {
	return ip.IsGlobalUnicast() && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsUnspecified() && !ip.IsMulticast()
}

// ValidLiandongShopURL reports whether raw is a valid Liandong storefront URL.
func ValidLiandongShopURL(raw string) bool {
	_, _, _, _, err := ParseLiandongShopURL(raw)
	return err == nil
}

// LiandongShopOriginChanged prevents sending saved merchant credentials to a different host.
func LiandongShopOriginChanged(previous, next string) bool {
	if previous == next {
		return false
	}
	_, oldOrigin, _, _, _ := ParseLiandongShopURL(previous)
	_, newOrigin, _, _, _ := ParseLiandongShopURL(next)
	return oldOrigin != newOrigin
}

// ValidateLiandongProxyURL validates an optional custom proxy URL (http/https/socks5/socks5h).
func ValidateLiandongProxyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, "\r\n\t ") {
		return "", fmt.Errorf("proxy URL must not contain whitespace")
	}
	normalized, parsed, err := proxyurl.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid proxy URL")
	}
	if parsed.Scheme == "ipv6" || strings.HasSuffix(parsed.Host, ":") || (parsed.Path != "" && parsed.Path != "/") || strings.ContainsAny(trimmed, "?#") {
		return "", fmt.Errorf("invalid proxy URL")
	}
	if port := parsed.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("invalid proxy port")
		}
	}
	return normalized, nil
}

// ParseLiandongGoodsMap parses a JSON-encoded list of goods_key -> face mappings.
func ParseLiandongGoodsMap(raw string) ([]LiandongGoodsMapping, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []LiandongGoodsMapping{}, nil
	}
	var items []LiandongGoodsMapping
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return nil, fmt.Errorf("invalid liandong goods mapping JSON")
	}
	return NormalizeLiandongGoodsMap(items)
}

// NormalizeLiandongGoodsMap validates, deduplicates, and sorts goods_key -> face mappings.
func NormalizeLiandongGoodsMap(items []LiandongGoodsMapping) ([]LiandongGoodsMapping, error) {
	if len(items) > liandongMaxGoodsMappings {
		return nil, fmt.Errorf("too many liandong goods mappings (max %d)", liandongMaxGoodsMappings)
	}
	seenKey := make(map[string]struct{}, len(items))
	seenFace := make(map[int]struct{}, len(items))
	out := make([]LiandongGoodsMapping, 0, len(items))
	for _, item := range items {
		key := strings.TrimSpace(item.GoodsKey)
		if key == "" && item.Face == 0 {
			continue
		}
		if !liandongGoodsKeyPattern.MatchString(key) {
			return nil, fmt.Errorf("invalid liandong goods_key: %q", key)
		}
		if item.Face <= 0 || item.Face > 100000 {
			return nil, fmt.Errorf("invalid liandong face value for %q", key)
		}
		if _, dup := seenKey[key]; dup {
			return nil, fmt.Errorf("duplicate liandong goods_key: %q", key)
		}
		if _, dup := seenFace[item.Face]; dup {
			return nil, fmt.Errorf("duplicate liandong face value: %d", item.Face)
		}
		seenKey[key] = struct{}{}
		seenFace[item.Face] = struct{}{}
		out = append(out, LiandongGoodsMapping{GoodsKey: key, Face: item.Face})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Face != out[j].Face {
			return out[i].Face < out[j].Face
		}
		return out[i].GoodsKey < out[j].GoodsKey
	})
	return out, nil
}

// EncodeLiandongGoodsMap serializes normalized goods mappings to compact JSON.
func EncodeLiandongGoodsMap(items []LiandongGoodsMapping) string {
	norm, err := NormalizeLiandongGoodsMap(items)
	if err != nil || len(norm) == 0 {
		return "[]"
	}
	b, err := json.Marshal(norm)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (c LiandongDirectConfig) goodsKeyToFace() map[string]int {
	out := make(map[string]int, len(c.GoodsMap))
	for _, m := range c.GoodsMap {
		out[m.GoodsKey] = m.Face
	}
	return out
}

func (c LiandongDirectConfig) goodsKeyForFace(face int) string {
	for _, m := range c.GoodsMap {
		if m.Face == face {
			return m.GoodsKey
		}
	}
	return ""
}

func ldValidFen(face, fen int) bool {
	return face > 0 && fen >= face*20 && fen <= face*110
}

func ldValidPayFen(face, fen int) bool {
	return face > 0 && fen >= 1 && fen <= face*110
}

func liandongFormatFen(fen int) json.Number {
	return json.Number(fmt.Sprintf("%d.%02d", fen/100, fen%100))
}

type resolvedLiandongProxy struct {
	Mode    string // "pool", "custom", or "direct"
	URL     string // raw URL (may include credentials, never return to UI)
	Summary string // safe display label/masked URL
}

func (s *CatfkService) loadLiandongConfig(ctx context.Context, override *LiandongProbeOverride) (LiandongDirectConfig, error) {
	var cfg LiandongDirectConfig
	cfg.DisplayName = liandongDefaultDisplayName
	if s != nil && s.settings != nil && s.settings.settingRepo != nil {
		vals, err := s.settings.settingRepo.GetMultiple(ctx, []string{
			SettingKeyLiandongEnabled,
			SettingKeyLiandongDisplayName,
			SettingKeyLiandongShopURL,
			SettingKeyLiandongMerchantToken,
			SettingKeyLiandongMerchantCookie,
			SettingKeyLiandongProxyID,
			SettingKeyLiandongProxyURL,
			SettingKeyLiandongGoodsMap,
			SettingKeyLiandongSyncPricing,
		})
		if err != nil {
			return cfg, err
		}
		cfg.Enabled = vals[SettingKeyLiandongEnabled] == "true"
		if name := strings.TrimSpace(vals[SettingKeyLiandongDisplayName]); name != "" {
			cfg.DisplayName = name
		}
		cfg.ShopURL = strings.TrimSpace(vals[SettingKeyLiandongShopURL])
		cfg.MerchantToken = strings.TrimSpace(vals[SettingKeyLiandongMerchantToken])
		cfg.MerchantCookie = strings.TrimSpace(vals[SettingKeyLiandongMerchantCookie])
		if raw := strings.TrimSpace(vals[SettingKeyLiandongProxyID]); raw != "" {
			pid, e := strconv.ParseInt(raw, 10, 64)
			if e != nil || pid < 0 {
				return cfg, errLDProxyUnavailable
			}
			cfg.ProxyID = pid
		}
		cfg.ProxyURL = strings.TrimSpace(vals[SettingKeyLiandongProxyURL])
		cfg.SyncPricing = vals[SettingKeyLiandongSyncPricing] == "true"
		if parsed, e := ParseLiandongGoodsMap(vals[SettingKeyLiandongGoodsMap]); e == nil {
			cfg.GoodsMap = parsed
		}
	}

	if override != nil {
		if override.ShopURL != nil {
			next := strings.TrimSpace(*override.ShopURL)
			if LiandongShopOriginChanged(cfg.ShopURL, next) {
				cfg.MerchantToken = ""
				cfg.MerchantCookie = ""
			}
			cfg.ShopURL = next
		}
		if override.ClearMerchantToken {
			cfg.MerchantToken = ""
		} else if override.MerchantToken != nil && strings.TrimSpace(*override.MerchantToken) != "" {
			cfg.MerchantToken = strings.TrimSpace(*override.MerchantToken)
		}
		if override.ClearMerchantCookie {
			cfg.MerchantCookie = ""
		} else if override.MerchantCookie != nil && strings.TrimSpace(*override.MerchantCookie) != "" {
			cfg.MerchantCookie = strings.TrimSpace(*override.MerchantCookie)
		}
		if override.ProxyID != nil {
			if *override.ProxyID < 0 {
				return cfg, errLDProxyUnavailable
			}
			cfg.ProxyID = *override.ProxyID
		}
		if override.ProxyURL != nil {
			raw := strings.TrimSpace(*override.ProxyURL)
			if raw == "" {
				cfg.ProxyURL = ""
			} else if IsMaskedProxyURL(raw) {
				if cfg.ProxyURL == "" {
					return cfg, errLDProxyUnavailable
				}
			} else {
				cfg.ProxyURL = raw
			}
		}
		if override.GoodsMapProvided {
			norm, err := NormalizeLiandongGoodsMap(override.GoodsMap)
			if err != nil {
				return cfg, infraerrors.BadRequest("LIANDONG_INVALID_GOODS_MAP", err.Error())
			}
			cfg.GoodsMap = norm
		}
		if override.SyncPricing != nil {
			cfg.SyncPricing = *override.SyncPricing
		}
	}

	if len(cfg.MerchantToken) > 2048 || len(cfg.MerchantCookie) > 8192 || strings.ContainsAny(cfg.MerchantToken+cfg.MerchantCookie, "\r\n") {
		return cfg, infraerrors.BadRequest("LIANDONG_INVALID_CREDENTIALS", "Invalid merchant credentials")
	}
	if cfg.ShopURL != "" {
		canonical, origin, token, category, err := ParseLiandongShopURL(cfg.ShopURL)
		if err != nil {
			return cfg, infraerrors.BadRequest("LIANDONG_INVALID_SHOP_URL", err.Error())
		}
		cfg.ShopURL = canonical
		cfg.Origin = origin
		cfg.ShopToken = token
		cfg.Category = category
	}
	if cfg.ProxyURL != "" {
		normalized, err := ValidateLiandongProxyURL(cfg.ProxyURL)
		if err != nil {
			return cfg, infraerrors.BadRequest("LIANDONG_INVALID_PROXY_URL", err.Error())
		}
		cfg.ProxyURL = normalized
	}
	return cfg, nil
}

func (s *CatfkService) resolveLiandongProxy(ctx context.Context, cfg LiandongDirectConfig) (resolvedLiandongProxy, error) {
	if cfg.ProxyID > 0 {
		if s == nil || s.proxyRepo == nil {
			return resolvedLiandongProxy{Mode: "pool"}, errLDProxyUnavailable
		}
		proxy, err := s.proxyRepo.GetByID(ctx, cfg.ProxyID)
		if err != nil || proxy == nil || !proxy.IsActive() || proxy.IsExpired(time.Now()) {
			return resolvedLiandongProxy{Mode: "pool", Summary: fmt.Sprintf("Proxy #%d", cfg.ProxyID)}, errLDProxyUnavailable
		}
		rawURL, parseErr := ValidateLiandongProxyURL(proxy.URL())
		if parseErr != nil || rawURL == "" || rawURL == blockedInitialProxyURL {
			return resolvedLiandongProxy{Mode: "pool", Summary: proxy.Name}, errLDProxyUnavailable
		}
		label := strings.TrimSpace(proxy.Name)
		if label == "" {
			label = fmt.Sprintf("Proxy #%d", proxy.ID)
		}
		return resolvedLiandongProxy{
			Mode:    "pool",
			URL:     rawURL,
			Summary: fmt.Sprintf("%s (%s://%s:%d)", label, proxy.Protocol, proxy.Host, proxy.Port),
		}, nil
	}
	if cfg.ProxyURL != "" {
		return resolvedLiandongProxy{
			Mode:    "custom",
			URL:     cfg.ProxyURL,
			Summary: MaskProxyURL(cfg.ProxyURL),
		}, nil
	}
	return resolvedLiandongProxy{
		Mode:    "direct",
		URL:     "",
		Summary: "Direct",
	}, nil
}
