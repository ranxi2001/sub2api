package service

import (
	"context"
	"time"
)

func astraTicketAccountEligible(ctx context.Context, a *Account) bool {
	if a.RequireInitialProxy() {
		return false
	}
	if a != nil && (a.AuthConnectionID != "" || a.HasManagedOpenAIConnections()) {
		return false
	}
	// Explicit preparation can restore a target paused by Astra scheduling, but
	// never bypasses authentication, expiry, transport or upstream cooldowns.
	if a == nil || !a.IsActive() || !isOpenAICodexTicketAccount(a, OpenAICodexStateProbeDefaultModel) || a.ParentAccountID != nil {
		return false
	}
	now := time.Now()
	return (a.ExpiresAt == nil || now.Before(*a.ExpiresAt)) && !a.IsRateLimited() && !a.IsOverloaded() &&
		(a.TempUnschedulableUntil == nil || !now.Before(*a.TempUnschedulableUntil)) &&
		!a.isModelRateLimitedWithContext(ctx, OpenAICodexStateProbeDefaultModel)
}
