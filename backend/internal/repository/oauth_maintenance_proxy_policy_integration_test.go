//go:build integration

package repository

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestLiveMaintenanceProxyReadsPolicyAndPersistedBinding(t *testing.T) {
	ctx := t.Context()
	tx, err := integrationEntClient.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	cfg := service.DefaultOAuthAutoConfig()
	cfg.Enabled = true
	cfg.Platform = service.PlatformOpenAI
	cfg.AutoProxyEnabled = true
	cfg.GroupIDs = []int64{17}
	cfg.StaticProxyIDs = []int64{29}
	setPolicy := func() {
		raw, e := json.Marshal(cfg)
		require.NoError(t, e)
		_, e = client.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES($1,$2,NOW()) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, service.SettingKeyOAuthAutoConfig, string(raw))
		require.NoError(t, e)
	}
	setPolicy()
	a := mustCreateAccount(t, client, &service.Account{Name: "maintenance-unbound", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth})
	p := mustCreateProxy(t, client, &service.Proxy{Name: "maintenance-proxy", Host: "203.0.113.221", Port: 8080})
	repo := newProxyRepositoryWithSQL(client, nil)
	// An in-memory selection is not a persisted binding.
	a.ProxyID = &p.ID
	a.Proxy = p
	url, required, err := repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyUnavailable)
	require.True(t, required)
	require.Empty(t, url)
	_, err = client.ExecContext(ctx, `UPDATE accounts SET proxy_id=$1 WHERE id=$2`, p.ID, a.ID)
	require.NoError(t, err)
	a.ProxyID = nil
	a.Proxy = nil // stale snapshot must use the committed database row.
	url, required, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.NoError(t, err)
	require.True(t, required)
	require.Equal(t, p.URL(), url)
	expired := time.Now().Add(-time.Minute)
	_, err = client.ExecContext(ctx, `UPDATE proxies SET expires_at=$1 WHERE id=$2`, expired, p.ID)
	require.NoError(t, err)
	_, _, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyUnavailable)
	_, err = client.ExecContext(ctx, `UPDATE proxies SET expires_at=NULL,fallback_mode='direct' WHERE id=$1`, p.ID)
	require.NoError(t, err)
	_, _, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyUnavailable)
	_, err = client.ExecContext(ctx, `UPDATE proxies SET fallback_mode='none',deleted_at=NOW() WHERE id=$1`, p.ID)
	require.NoError(t, err)
	_, _, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyUnavailable)
	cfg.AutoProxyEnabled = false
	setPolicy()
	_, required, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.NoError(t, err)
	require.False(t, required)
	a.Extra = map[string]any{service.OAuthInitialProxyRequiredExtraKey: true}
	_, required, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyUnavailable)
	require.True(t, required)
	cfg.AutoProxyEnabled = true
	cfg.Platform = service.PlatformGemini
	setPolicy()
	a.Extra = nil
	_, required, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.NoError(t, err)
	require.False(t, required)
	// The permanent database marker outranks a stale pre-binding snapshot and
	// a disabled template, including after the configured proxy later expires.
	_, err = client.ExecContext(ctx, `UPDATE proxies SET expires_at=NULL,deleted_at=NULL WHERE id=$1`, p.ID)
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_build_object('oauth_initial_proxy_required',true) WHERE id=$1`, a.ID)
	require.NoError(t, err)
	cfg.Enabled = false
	setPolicy()
	a.Extra = nil
	url, required, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.NoError(t, err)
	require.True(t, required)
	require.Equal(t, p.URL(), url)
	_, err = client.ExecContext(ctx, `UPDATE proxies SET expires_at=$1 WHERE id=$2`, expired, p.ID)
	require.NoError(t, err)
	_, required, err = repo.ResolveOAuthMaintenanceProxy(ctx, a)
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyUnavailable)
	require.True(t, required)

}
