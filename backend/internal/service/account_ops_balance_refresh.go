package service

import (
	"context"
	"time"
)

// AccountOpsBalanceRefreshResult describes an explicit collection attempt. The
// page reloads persisted threshold accounts; a raw response is never a balance.
type AccountOpsBalanceRefreshResult struct {
	AccountID     int64  `json:"account_id"`
	BalanceStatus string `json:"balance_status"`
}

func (s *UpstreamBillingProbeService) SetCNBalanceService(balance *CNProviderBalanceService) {
	s.cnBalance = balance
}

// RefreshAccountOpsBalance selects the supported collector from the saved
// identity, never from the browser's platform or an old balance observation.
// The CN path only collects an observation. It does not enable collection,
// synchronize rates/groups or run CN scheduling.
func (s *UpstreamBillingProbeService) RefreshAccountOpsBalance(ctx context.Context, accountID int64) (*AccountOpsBalanceRefreshResult, error) {
	if s == nil || s.accountRepo == nil {
		return nil, ErrUpstreamBillingProbeUnavailable
	}
	a, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if a == nil || a.Type != AccountTypeAPIKey {
		return nil, ErrUpstreamBillingProbeAccountInvalid
	}
	out := &AccountOpsBalanceRefreshResult{AccountID: accountID, BalanceStatus: "failed"}
	if cnBalanceObservationEligible(a) {
		if s.cnBalance == nil {
			return nil, ErrUpstreamBillingProbeUnavailable
		}
		result, err := s.cnBalance.QueryBalanceForAccount(ctx, a)
		if err != nil {
			// Provider errors may include response text or a private transport URL.
			// The persisted failure is consumed on the subsequent read.
			return out, nil
		}
		if result != nil && result.Success && result.Available && result.Persisted {
			latest, err := s.accountRepo.GetByID(ctx, accountID)
			if err != nil {
				return nil, err
			}
			if item, ok := opsCNBalanceAccount(latest, time.Now()); ok {
				out.BalanceStatus = item.BalanceStatus
			}
		}
		return out, nil
	}
	// Unsupported official providers and third-party relays retain the legacy
	// upstream probe, including its explicit rate/group synchronization settings.
	snapshot, err := s.ProbeAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if snapshot != nil && snapshot.Balance != nil {
		out.BalanceStatus = snapshot.Balance.Status
	}
	return out, nil
}
