package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/nativeipv6"
)

const OAuthInitialProxyRequiredExtraKey = "oauth_initial_proxy_required"

// A malformed, nonempty proxy is rejected by proxyurl.Parse before a socket is
// opened. Never use an empty string or a loopback listener as a blocked route.
const blockedInitialProxyURL = "http://[oauth-initial-proxy-unavailable"

var ErrOAuthInitialProxyUnavailable = infraerrors.ServiceUnavailable("OAUTH_INITIAL_PROXY_UNAVAILABLE", "The required static proxy is unavailable; direct fallback is disabled")

func (a *Account) RequireInitialProxy() bool {
	if a == nil {
		return false
	}
	required, _ := a.Extra[OAuthInitialProxyRequiredExtraKey].(bool)
	return required
}

func (a *Account) ValidateInitialProxy() error {
	if !a.RequireInitialProxy() {
		if a != nil && a.Proxy.IsNativeIPv6() && (a.ProxyID == nil || *a.ProxyID != a.Proxy.ID ||
			!a.Proxy.IsActive() || !nativeipv6.IsReady(a.Proxy.Host)) {
			return ErrNativeIPv6Unavailable
		}
		return nil
	}
	if a.ProxyID == nil || a.Proxy == nil || a.Proxy.ID != *a.ProxyID || !IsInitialStaticProxy(a.Proxy, time.Now()) {
		return ErrOAuthInitialProxyUnavailable
	}
	return nil
}

// GuardInitialProxy runs after hydration. Copy the shared proxy before attaching
// account-specific enforcement; legacy accounts bound to it keep their behavior.
// Keeping a nonnil blocked proxy also protects existing optional-proxy callers.
func (a *Account) GuardInitialProxy() {
	if !a.RequireInitialProxy() {
		return
	}
	p := Proxy{}
	if a.ProxyID != nil && a.Proxy != nil && a.Proxy.ID == *a.ProxyID {
		p = *a.Proxy
	}
	p.RequireValid = true
	a.Proxy = &p
	// A corrupt/legacy snapshot with no ID must still enter optional-proxy branches.
	// Zero is never a real persisted proxy and ValidateInitialProxy rejects it.
	if a.ProxyID == nil {
		blockedID := int64(0)
		a.ProxyID = &blockedID
	}
}

// resolveInitialProxy refreshes the saved proxy for background maintenance, where
// a failed repository lookup previously left the URL empty and silently direct.
func resolveInitialProxy(ctx context.Context, a *Account, repo ProxyRepository) (string, error) {
	if a == nil || a.ProxyID == nil || repo == nil {
		return "", ErrOAuthInitialProxyUnavailable
	}
	p, err := repo.GetByID(ctx, *a.ProxyID)
	if !a.RequireInitialProxy() && a.Proxy.IsNativeIPv6() {
		if err != nil || !p.IsNativeIPv6() || p.ID != *a.ProxyID || p.Host != a.Proxy.Host ||
			!p.IsActive() || !nativeipv6.IsReady(p.Host) {
			return "", ErrNativeIPv6Unavailable
		}
		return p.URL(), nil
	}
	if err != nil || p == nil || p.ID != *a.ProxyID || !IsInitialStaticProxy(p, time.Now()) {
		return "", ErrOAuthInitialProxyUnavailable
	}
	return p.URL(), nil
}

// Explicit background harvest may own an independent exit. Fixed-proxy OAuth
// uses its native session and never starts this collection workflow.
var ErrOAuthInitialProxyRouteConflict = infraerrors.ServiceUnavailable("OAUTH_INITIAL_PROXY_ROUTE_CONFLICT", "The required static proxy is incompatible with ticket harvest or managed authorization routing; no request was sent")
