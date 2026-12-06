package service

import "context"

// Production repositories resolve this against current settings and the saved
// binding, so stale account snapshots cannot turn mandatory proxy use into a
// direct request. Optional capability keeps existing external/test repositories
// compatible; permanent account guards at the call sites remain in effect.
type oauthMaintenanceProxyResolver interface {
	ResolveOAuthMaintenanceProxy(context.Context, *Account) (string, bool, error)
}

func requiredOAuthMaintenanceProxy(ctx context.Context, account *Account, source any) (string, bool, error) {
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeOAuth {
		return "", false, nil
	}
	if resolver, ok := source.(oauthMaintenanceProxyResolver); ok {
		return resolver.ResolveOAuthMaintenanceProxy(ctx, account)
	}
	return "", false, nil
}
