package service

import (
	"context"
	"fmt"
	"time"
)

type initialOAuthProxyContextKey struct{}
type initialOAuthProxyReservation struct {
	id      int64
	url     string
	expires time.Time
}

type initialOAuthProxyReserver interface {
	ReserveInitialOAuthProxy(context.Context, []int64) (*Proxy, error)
}

type explicitOAuthProxyKey struct{}

// WithExplicitOAuthProxy carries the administrator's choice through token
// exchange. A missing lookup must never restore an old session or go direct.
func WithExplicitOAuthProxy(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, explicitOAuthProxyKey{}, id)
}

// PrepareInitialOAuthProxy commits a credential-free binding before handlers
// exchange tokens, discover accounts or change upstream privacy settings.
func (s *adminServiceImpl) PrepareInitialOAuthProxy(ctx context.Context, platform string) (context.Context, *int64, error) {
	if _, observer := ObserverGroupIDs(ctx); observer {
		return ctx, nil, nil
	}
	if s.settingService == nil {
		return ctx, nil, nil
	}
	cfg, err := s.settingService.GetOAuthAutoConfig(ctx)
	if err != nil {
		return ctx, nil, err
	}
	if !cfg.Enabled || !cfg.AutoProxyEnabled || cfg.Platform != platform {
		return ctx, nil, nil
	}
	repo, ok := s.proxyRepo.(initialOAuthProxyReserver)
	if !ok {
		return ctx, nil, fmt.Errorf("OAuth proxy reservation is unavailable; direct fallback is disabled")
	}
	p, err := repo.ReserveInitialOAuthProxy(ctx, cfg.StaticProxyIDs)
	if err != nil {
		return ctx, nil, err
	}
	if !IsInitialStaticProxy(p, time.Now()) {
		return ctx, nil, fmt.Errorf("OAuth proxy reservation is invalid; direct fallback is disabled")
	}
	route := initialOAuthProxyReservation{id: p.ID, url: p.URL(), expires: time.Now().Add(14 * time.Minute)}
	return context.WithValue(ctx, initialOAuthProxyContextKey{}, route), &p.ID, nil
}

// Revalidate just before any accountless OAuth network call. A lookup failure
// cannot erase the mandatory proxy or reuse an old session's direct route.
func initialOAuthProxyURL(ctx context.Context, repo ProxyRepository, current string) (string, error) {
	if id, explicit := ctx.Value(explicitOAuthProxyKey{}).(int64); explicit {
		if id == 0 {
			return "", nil
		}
		if repo == nil {
			return "", ErrProxyNotFound
		}
		p, err := repo.GetByID(ctx, id)
		if err != nil || p == nil || p.ID != id {
			return "", ErrProxyNotFound
		}
		if p.IsNativeIPv6() {
			if err := (&Account{ProxyID: &id, Proxy: p}).ValidateInitialProxy(); err != nil {
				return "", err
			}
		}
		return p.URL(), nil
	}
	route, ok := ctx.Value(initialOAuthProxyContextKey{}).(initialOAuthProxyReservation)
	if !ok {
		return current, nil
	}
	if !time.Now().Before(route.expires) || repo == nil {
		return "", fmt.Errorf("OAuth proxy reservation expired; direct fallback is disabled")
	}
	p, err := repo.GetByID(ctx, route.id)
	if err != nil || !IsInitialStaticProxy(p, time.Now()) || p.URL() != route.url {
		return "", fmt.Errorf("OAuth proxy reservation is unavailable; direct fallback is disabled")
	}
	return route.url, nil
}
