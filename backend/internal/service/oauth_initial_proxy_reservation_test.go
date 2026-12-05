package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type reservationProxyStub struct {
	ProxyRepository
	proxy        *Proxy
	err          error
	reservations int
	ids          []int64
}

func (s *reservationProxyStub) ReserveInitialOAuthProxy(_ context.Context, ids []int64) (*Proxy, error) {
	s.reservations++
	s.ids = ids
	return s.proxy, s.err
}
func (s *reservationProxyStub) GetByID(context.Context, int64) (*Proxy, error) { return s.proxy, s.err }
func TestInitialOAuthReservationScopeAndFailClosed(t *testing.T) {
	cfg := DefaultOAuthAutoConfig()
	cfg.Enabled = true
	cfg.GroupIDs = []int64{2}
	cfg.AutoProxyEnabled = true
	cfg.StaticProxyIDs = []int64{73}
	p := &Proxy{ID: 73, Host: "203.0.113.73", Port: 8080, Protocol: "http", Status: StatusActive, FallbackMode: FallbackModeNone}
	for _, mode := range []string{"active", "disabled", "other_platform", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			c := cfg
			if mode == "disabled" {
				c.AutoProxyEnabled = false
			}
			raw, err := json.Marshal(c)
			require.NoError(t, err)
			repo := &reservationProxyStub{proxy: p}
			if mode == "unavailable" {
				repo.err = errors.New("offline")
			}
			svc := &adminServiceImpl{settingService: NewSettingService(&accountOpsSettingsStub{raw: string(raw)}, nil), proxyRepo: repo}
			platform := PlatformOpenAI
			if mode == "other_platform" {
				platform = PlatformGemini
			}
			ctx, id, err := svc.PrepareInitialOAuthProxy(context.Background(), platform)
			if mode == "unavailable" {
				require.Error(t, err)
				require.Nil(t, id)
				return
			}
			require.NoError(t, err)
			if mode == "disabled" || mode == "other_platform" {
				require.Nil(t, id)
				require.Zero(t, repo.reservations)
				return
			}
			require.Equal(t, p.ID, *id)
			require.Equal(t, c.StaticProxyIDs, repo.ids)
			rawURL, err := initialOAuthProxyURL(ctx, repo, "")
			require.NoError(t, err)
			require.Equal(t, p.URL(), rawURL)
			repo.err = errors.New("deleted")
			rawURL, err = initialOAuthProxyURL(ctx, repo, "http://old.invalid:8080")
			require.Error(t, err)
			require.Empty(t, rawURL)
		})
	}
}
func TestInitialOAuthReservationRefusesExpiredAndChangedExit(t *testing.T) {
	p := &Proxy{ID: 73, Host: "203.0.113.73", Port: 8080, Protocol: "http", Status: StatusActive, FallbackMode: FallbackModeNone}
	repo := &reservationProxyStub{proxy: p}
	for _, mode := range []string{"expired", "changed", "direct", "inactive"} {
		t.Run(mode, func(t *testing.T) {
			cp := *p
			repo.proxy = &cp
			route := initialOAuthProxyReservation{id: p.ID, url: p.URL(), expires: time.Now().Add(time.Minute)}
			switch mode {
			case "expired":
				route.expires = time.Now().Add(-time.Second)
			case "changed":
				cp.Host = "203.0.113.74"
			case "direct":
				cp.FallbackMode = FallbackModeDirect
			case "inactive":
				cp.Status = "inactive"
			}
			ctx := context.WithValue(context.Background(), initialOAuthProxyContextKey{}, route)
			result, err := initialOAuthProxyURL(ctx, repo, "")
			require.Error(t, err)
			require.Empty(t, result)
		})
	}
}

func TestInitialOAuthReservationOverridesSessionAndRawRefresh(t *testing.T) {
	svc, repo, client, input := oauthRequestProxyFixture(t, false)
	input.ProxyMode = ""
	input.ProxyIDs = nil
	route := initialOAuthProxyReservation{id: 22, url: repo.proxies[22].URL(), expires: time.Now().Add(time.Minute)}
	ctx := context.WithValue(context.Background(), initialOAuthProxyContextKey{}, route)
	_, err := svc.ExchangeCode(ctx, input)
	require.NoError(t, err)
	require.Equal(t, []string{repo.proxies[22].URL()}, client.proxies, "a direct or obsolete session cannot replace the committed reservation")
	refreshClient := &openAIMaintenanceOAuthClient{}
	refreshService := NewOpenAIOAuthService(repo, refreshClient)
	t.Cleanup(refreshService.Stop)
	_, err = refreshService.RefreshTokenWithClientID(ctx, "fixture-refresh", "", "")
	require.ErrorContains(t, err, "fake token endpoint")
	require.Equal(t, []string{repo.proxies[22].URL()}, refreshClient.proxies)
	delete(repo.proxies, 22)
	_, err = refreshService.RefreshTokenWithClientID(ctx, "fixture-refresh", "", "")
	require.ErrorContains(t, err, "direct fallback is disabled")
	require.Len(t, refreshClient.proxies, 1, "unavailable reservation must stop before client invocation")
}
