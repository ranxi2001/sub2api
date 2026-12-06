package repository

import (
	"context"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *proxyRepository) ResolveOAuthMaintenanceProxy(ctx context.Context, a *service.Account) (string, bool, error) {
	return resolveOAuthMaintenanceProxy(ctx, r.client, a)
}
func (r *accountRepository) ResolveOAuthMaintenanceProxy(ctx context.Context, a *service.Account) (string, bool, error) {
	return resolveOAuthMaintenanceProxy(ctx, r.client, a)
}

// No credentials, writes or external probes. Always refresh the database binding
// when policy is enabled; a selected-but-unsaved in-memory proxy is not enough.
func resolveOAuthMaintenanceProxy(ctx context.Context, client *dbent.Client, a *service.Account) (string, bool, error) {
	if a == nil || a.Platform != service.PlatformOpenAI || a.Type != service.AccountTypeOAuth {
		return "", false, nil
	}
	cfg, err := service.GetOAuthAutoConfig(ctx, NewSettingRepository(client))
	if err != nil {
		return "", true, service.ErrOAuthInitialProxyUnavailable
	}
	required := a.RequireInitialProxy() || (cfg.Enabled && cfg.Platform == service.PlatformOpenAI && cfg.AutoProxyEnabled)
	if !required {
		return "", false, nil
	}
	saved, err := client.Account.Query().Where(dbaccount.IDEQ(a.ID), dbaccount.DeletedAtIsNil()).Select(dbaccount.FieldID, dbaccount.FieldProxyID, dbaccount.FieldPlatform, dbaccount.FieldType).WithProxy().Only(ctx)
	if err != nil || saved.ProxyID == nil || saved.Platform != service.PlatformOpenAI || saved.Type != service.AccountTypeOAuth {
		return "", true, service.ErrOAuthInitialProxyUnavailable
	}
	if saved.Edges.Proxy == nil || saved.Edges.Proxy.DeletedAt != nil {
		return "", true, service.ErrOAuthInitialProxyUnavailable
	}
	proxy := proxyEntityToService(saved.Edges.Proxy)
	if proxy == nil || proxy.ID != *saved.ProxyID || !service.IsInitialStaticProxy(proxy, time.Now()) {
		return "", true, service.ErrOAuthInitialProxyUnavailable
	}
	return proxy.URL(), true, nil
}
