package service

import (
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/nativeipv6"
)

const (
	FallbackModeNone   = "none"
	FallbackModeProxy  = "proxy"
	FallbackModeDirect = "direct"
)

type Proxy struct {
	// RequireValid is account-owned runtime policy, never a proxy setting.
	RequireValid   bool `json:"-"`
	ID             int64
	Name           string
	Protocol       string
	Host           string
	Port           int
	MihomoNodeID   string
	Username       string
	Password       string
	Status         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ExpiresAt      *time.Time
	FallbackMode   string
	BackupProxyID  *int64
	ExpiryWarnDays int
}

func (p *Proxy) IsActive() bool {
	return p.Status == StatusActive
}

// IsExpired 报告代理是否已过期（基于 expires_at，与 status 无关）。
func (p *Proxy) IsExpired(now time.Time) bool {
	return p.ExpiresAt != nil && !p.ExpiresAt.After(now)
}

// IsNativeIPv6 reports whether this entry is one of a host's own IPv6 source
// addresses instead of a proxy server.
func (p *Proxy) IsNativeIPv6() bool {
	return p != nil && p.Protocol == nativeipv6.Scheme
}

func (p *Proxy) URL() string {
	if p.RequireValid && !IsInitialStaticProxy(p, time.Now()) {
		return blockedInitialProxyURL
	}
	if p.IsNativeIPv6() {
		if !p.IsActive() {
			return blockedInitialProxyURL
		}
		return nativeipv6.SourceURL(p.Host)
	}
	u := &url.URL{
		Scheme: p.Protocol,
		Host:   net.JoinHostPort(p.Host, strconv.Itoa(p.Port)),
	}
	if p.Username != "" && p.Password != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return u.String()
}

type ProxyWithAccountCount struct {
	OAuthUsageToday int64
	Proxy
	AccountCount   int64
	LatencyMs      *int64
	LatencyStatus  string
	LatencyMessage string
	IPAddress      string
	Country        string
	CountryCode    string
	Region         string
	City           string
	QualityStatus  string
	QualityScore   *int
	QualityGrade   string
	QualitySummary string
	QualityChecked *int64
	LatencyChecked *time.Time
}

type ProxyAccountSummary struct {
	ID       int64
	Name     string
	Platform string
	Type     string
	Notes    *string
}
