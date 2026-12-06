package service

import (
	"net/netip"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Pool exhaustion is actionable and must reach every admin OAuth/import entry.
var ErrOAuthInitialProxyPoolExhausted = infraerrors.Conflict("OAUTH_INITIAL_PROXY_POOL_EXHAUSTED", "无法自动分配 IP，请补充 IP 代理池后再添加 OAuth 账号")

// A pool is an explicit set of static, public IP proxies. DNS aliases, internal
// relays, managed Mihomo nodes and any fallback configuration are excluded.
func IsInitialStaticProxy(p *Proxy, now time.Time) bool {
	if p == nil || !p.IsActive() || p.IsExpired(now) || p.MihomoNodeID != "" || p.BackupProxyID != nil || (p.FallbackMode != "" && p.FallbackMode != FallbackModeNone) || p.Port < 1 || p.Port > 65535 {
		return false
	}
	switch p.Protocol {
	case "http", "https", "socks5", "socks5h":
	default:
		return false
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(p.Host))
	return err == nil && ip.Zone() == "" && !ip.Is4In6() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()
}

func validateInitialProxyPool(c OAuthAutoConfig) error {
	bad := func() error {
		return infraerrors.BadRequest("OAUTH_INITIAL_PROXY_POOL_INVALID", "Select 1–200 unique static proxy IDs; direct fallback is disabled")
	}
	if c.AutoProxyEnabled && len(c.StaticProxyIDs) == 0 || len(c.StaticProxyIDs) > 200 {
		return bad()
	}
	seen := map[int64]bool{}
	for _, id := range c.StaticProxyIDs {
		if id <= 0 || seen[id] {
			return bad()
		}
		seen[id] = true
	}
	return nil
}
