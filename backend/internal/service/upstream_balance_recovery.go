package service

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"time"
)

// This exact, application-owned reason separates recoverable balance failures
// from authentication failures and legacy errors whose scheduling intent is unknown.
const UpstreamBalanceExhaustedError = "Upstream balance exhausted (403): waiting for a fresh positive balance"

func IsUpstreamBalanceRecoveryPending(a *Account) bool {
	return a != nil && a.Type == AccountTypeAPIKey && a.Status == StatusError &&
		a.ErrorMessage == UpstreamBalanceExhaustedError && a.Schedulable
}

func upstreamBillingProbeCollectible(a *Account) bool {
	return a != nil && (a.IsActive() || IsUpstreamBalanceRecoveryPending(a))
}

type upstreamBalanceFailureWriter interface {
	// SetUpstreamBalanceError reports whether this observation changed the
	// current account. Stale identity/state is a successful no-op (false, nil);
	// only an applied, committed write may publish a runtime scheduling block.
	SetUpstreamBalanceError(context.Context, *Account) (bool, error)
}

func (s *RateLimitService) handleUpstreamBalance403(ctx context.Context, a *Account, body []byte) bool {
	if a == nil || a.Type != AccountTypeAPIKey || upstreamBillingProbeTargetIsOfficialAPI(a.GetCredential("base_url")) {
		return false
	}
	kind, _ := classifyAccountOpsFailure(a.Platform, http.StatusForbidden, nil, body)
	if kind != "balance_low" {
		return false
	}
	writer, ok := s.accountRepo.(upstreamBalanceFailureWriter)
	if !ok {
		return false
	}
	if applied, err := writer.SetUpstreamBalanceError(ctx, a); err != nil {
		slog.Warn("upstream_balance_block_failed", "account_id", a.ID, "error", err)
	} else if applied {
		s.notifyAccountSchedulingBlocked(a, time.Time{}, "upstream_balance_exhausted")
	}
	return true
}

// UpstreamBalanceAllowsRecovery accepts only a new successful observation from
// this collection attempt. Rate-card success and retained historical data are
// insufficient. Positive wallet funds cannot override a depleted key quota.
func UpstreamBalanceAllowsRecovery(s *UpstreamBillingProbeSnapshot, now time.Time) bool {
	if s == nil || s.Balance == nil || s.LastAttemptAt.IsZero() {
		return false
	}
	b := s.Balance
	if b.Status != UpstreamBillingProbeStatusOK || b.ReceivedAt == nil || b.FreshUntil == nil ||
		!b.ReceivedAt.Equal(s.LastAttemptAt) || !b.LastAttemptAt.Equal(s.LastAttemptAt) ||
		!now.Before(*b.FreshUntil) || b.ReceivedAt.After(now) {
		return false
	}
	if valid, _ := b.Data["is_valid"].(bool); !valid {
		return false
	}
	if status, _ := b.Data["key_status"].(string); status != "" && status != "active" {
		return false
	}
	if expires, _ := b.Data["expires_at"].(string); expires != "" {
		until, err := time.Parse(time.RFC3339, expires)
		if err != nil || !now.Before(until) {
			return false
		}
	}
	// The parser has already normalized these windows. A wallet top-up must
	// not override a separate quota window that is still exhausted.
	if windows, ok := b.Data["windows"].([]map[string]any); ok {
		for _, window := range windows {
			limit, hasLimit := window["limit"].(float64)
			used, hasUsed := window["used"].(float64)
			if !hasLimit || !hasUsed || used >= limit {
				return false
			}
		}
	}
	if source, _ := b.Data["source"].(string); source == "new_api" {
		if ready, _ := b.Data["recovery_ready"].(bool); !ready {
			return false
		}
	}
	positive := func(key string) bool {
		v, ok := b.Data[key].(float64)
		return ok && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0
	}
	if _, hasWallet := b.Data["wallet_balance"]; hasWallet && !positive("wallet_balance") {
		return false
	}
	return positive("remaining")
}
