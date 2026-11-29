package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strings"
	"time"
)

const cnBalanceExtraSuffixObservation = "balance_observation"

// Observation ordering and identity admission must be shared across replicas.
// Repositories without this capability cannot publish threshold observations.
type cnBalanceSnapshotWriter interface {
	CNBalanceObservationTime(context.Context) (time.Time, error)
	UpdateCNBalanceSnapshot(context.Context, *Account, time.Time, map[string]any) (bool, error)
}

func (s *CNProviderBalanceService) persistCNBalanceSnapshot(ctx context.Context, a *Account, result *CNProviderBalanceResult, updates map[string]any) (bool, error) {
	if !cnBalanceObservationEligible(a) {
		err := s.accountRepo.UpdateExtra(ctx, a.ID, updates)
		return err == nil, err
	}
	writer, ok := s.accountRepo.(cnBalanceSnapshotWriter)
	if !ok {
		return false, errors.New("CN balance repository does not support guarded observations")
	}
	observed, err := writer.CNBalanceObservationTime(ctx)
	if err != nil {
		return false, err
	}
	updates[cnExtraKey(a.Platform, cnBalanceExtraSuffixObservation)] = s.balanceObservation(a, result, observed)
	return writer.UpdateCNBalanceSnapshot(ctx, a, observed, updates)
}

// Legacy balance fields retain the last success even after a failed query and
// have no expiry or endpoint identity. Only these complete observations can
// establish a current threshold value. Existing display fields stay unchanged.
type cnBalanceObservation struct {
	Identity   string    `json:"identity"`
	Status     string    `json:"status"`
	ObservedAt time.Time `json:"observed_at"`
	FreshUntil time.Time `json:"fresh_until"`
	Balance    *float64  `json:"balance,omitempty"`
	Currency   string    `json:"currency,omitempty"`
	Available  bool      `json:"available"`
}

func cnBalanceObservationEligible(a *Account) bool {
	if a == nil || a.Type != AccountTypeAPIKey || a.IsCodingPlan() {
		return false
	}
	var host string
	switch a.Platform {
	case PlatformDeepseek:
		host = "api.deepseek.com"
	case PlatformKimi:
		// The existing Kimi balance query always uses Moonshot CN (CNY).
		host = "api.moonshot.cn"
	default:
		return false
	}
	u, err := url.Parse(strings.TrimSpace(a.GetOpenAIBaseURL()))
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), host) &&
		u.User == nil && (u.Port() == "" || u.Port() == "443")
}

func (s *CNProviderBalanceService) balanceObservation(a *Account, result *CNProviderBalanceResult, now time.Time) cnBalanceObservation {
	o := cnBalanceObservation{Identity: opsAccountIdentity(a), Status: "failed", ObservedAt: now}
	if result != nil && result.Success {
		o.Status, o.Balance, o.Currency, o.Available = "ok", &result.Balance, result.Currency, result.Available
		// Capture the existing two-cycle CN validity horizon at observation time;
		// later configuration changes must not extend an old sample's lifetime.
		o.FreshUntil = now.Add(cnBalanceCheckCooldown(s.cfg))
	}
	return o
}

func opsCNBalanceAccount(a *Account, now time.Time) (AccountOpsBalanceAccount, bool) {
	if !cnBalanceObservationEligible(a) {
		return AccountOpsBalanceAccount{}, false
	}
	raw, err := json.Marshal(a.Extra[cnExtraKey(a.Platform, cnBalanceExtraSuffixObservation)])
	if err != nil {
		return AccountOpsBalanceAccount{}, false
	}
	var o cnBalanceObservation
	if json.Unmarshal(raw, &o) != nil || o.Identity != opsAccountIdentity(a) || o.Status == "" {
		return AccountOpsBalanceAccount{}, false
	}
	item := AccountOpsBalanceAccount{AccountID: a.ID, AccountName: a.Name, Platform: a.Platform, Type: a.Type,
		Unit: o.Currency, BalanceStatus: "unknown", ReceivedAt: &o.ObservedAt, UsageWindows: []AccountOpsUsageWindow{}}
	if o.Status == "failed" || (o.Status == "ok" && !o.Available) {
		item.BalanceStatus = "failed"
		return item, true
	}
	if o.Status != "ok" || o.Balance == nil || math.IsNaN(*o.Balance) || math.IsInf(*o.Balance, 0) ||
		(o.Currency != "CNY" && o.Currency != "USD") || o.ObservedAt.IsZero() || o.ObservedAt.After(now) {
		return item, true
	}
	if !opsFresh(&o.ObservedAt, &o.FreshUntil, now) {
		item.BalanceStatus, item.LastKnownBalance = "stale", o.Balance
		return item, true
	}
	item.BalanceStatus, item.Balance = "ok", o.Balance
	return item, true
}
