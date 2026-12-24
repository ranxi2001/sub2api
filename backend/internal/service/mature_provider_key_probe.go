package service

import (
	"context"
	"math"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Balance derivation for key_probe providers.
//
// A key_probe provider holds no console credential: Sub2API upstreams do not
// expose one an operator could store. Its wallet balance is instead derived
// from the upstream_billing_probe balance snapshots that member accounts of
// its linked upstream channel already collect with their own API keys (the
// /v1/usage read). Derivation is a pure function of those snapshots so the
// operations patrol and this catalog can never disagree about the rules:
//
//   - only balance snapshots with status "ok" and a numeric remaining count;
//   - only snapshots received within the last two hours count as fresh;
//   - normally the newest fresh snapshot wins;
//   - when snapshots received within the last hour diverge significantly,
//     the channel almost certainly spans several sub-wallets (one upstream
//     account, several key wallets), so the lowest fresh reading wins — the
//     same conservative rule the patrol alerts on. A single wallet cannot
//     diverge this way: its snapshots move together as it spends.
//
// No fresh snapshot means the balance is unknown (nil), never zero.
const (
	KeyProbeBalanceMaxAge      = 2 * time.Hour
	KeyProbeBalanceFreshWindow = time.Hour
	// Divergence is significant when the spread inside the fresh window is
	// both material in absolute terms and large relative to the high reading.
	KeyProbeBalanceDivergenceAbs   = 1.0
	KeyProbeBalanceDivergenceRatio = 0.10
	// Snapshot clocks come from other instances; tolerate a small skew before
	// a future timestamp counts as broken rather than fresh.
	keyProbeBalanceClockSkew = 5 * time.Minute
)

// Sanitized last_error tokens for key_probe providers. They are stable
// machine-readable reasons, not upstream text.
const (
	KeyProbeBalanceNoChannel  = "key_probe_no_linked_channel"
	KeyProbeBalanceNoSnapshot = "key_probe_no_fresh_snapshot"
)

// KeyProbeBalanceSample is one member account's usable balance reading.
type KeyProbeBalanceSample struct {
	Balance    float64
	ReceivedAt time.Time
	Currency   string
}

// KeyProbeSampleFromSnapshot extracts the usable balance reading from one
// account's stored balance snapshot. Snapshots that failed, are unsupported,
// carry no numeric remaining, or describe an unlimited subscription headroom
// yield no sample: none of them is a wallet balance.
func KeyProbeSampleFromSnapshot(snap *UpstreamBalanceSnapshot) (KeyProbeBalanceSample, bool) {
	if snap == nil || snap.Status != UpstreamBillingProbeStatusOK || snap.ReceivedAt == nil {
		return KeyProbeBalanceSample{}, false
	}
	if unlimited, ok := snap.Data["unlimited"].(bool); ok && unlimited {
		return KeyProbeBalanceSample{}, false
	}
	remaining, ok := snap.Data["remaining"].(float64)
	if !ok || math.IsNaN(remaining) || math.IsInf(remaining, 0) {
		return KeyProbeBalanceSample{}, false
	}
	sample := KeyProbeBalanceSample{Balance: remaining, ReceivedAt: *snap.ReceivedAt}
	if unit, ok := snap.Data["unit"].(string); ok {
		unit = strings.ToUpper(strings.TrimSpace(unit))
		if len(unit) >= 1 && len(unit) <= 8 {
			sample.Currency = unit
		}
	}
	return sample, true
}

// DeriveKeyProbeBalance reduces fresh member snapshots to the provider's
// balance, the chosen snapshot's receive time, and its currency. All three
// results are empty when no snapshot is fresh enough to trust.
func DeriveKeyProbeBalance(samples []KeyProbeBalanceSample, now time.Time) (*float64, *time.Time, string) {
	fresh := make([]KeyProbeBalanceSample, 0, len(samples))
	for _, s := range samples {
		if s.ReceivedAt.After(now.Add(keyProbeBalanceClockSkew)) {
			continue
		}
		if now.Sub(s.ReceivedAt) > KeyProbeBalanceMaxAge {
			continue
		}
		fresh = append(fresh, s)
	}
	if len(fresh) == 0 {
		return nil, nil, ""
	}
	latest := fresh[0]
	for _, s := range fresh[1:] {
		if s.ReceivedAt.After(latest.ReceivedAt) {
			latest = s
		}
	}
	chosen := latest
	recent := make([]KeyProbeBalanceSample, 0, len(fresh))
	for _, s := range fresh {
		if now.Sub(s.ReceivedAt) <= KeyProbeBalanceFreshWindow {
			recent = append(recent, s)
		}
	}
	if len(recent) >= 2 {
		low, high := recent[0], recent[0]
		for _, s := range recent[1:] {
			if s.Balance < low.Balance {
				low = s
			}
			if s.Balance > high.Balance {
				high = s
			}
		}
		spread := high.Balance - low.Balance
		if spread > KeyProbeBalanceDivergenceAbs && spread > KeyProbeBalanceDivergenceRatio*high.Balance {
			chosen = low
		}
	}
	balance, observedAt := chosen.Balance, chosen.ReceivedAt
	return &balance, &observedAt, chosen.Currency
}

// KeyProbeBalanceRepository is an optional repository capability, kept off
// MatureProviderRepository so existing implementations and test stubs do not
// grow a method they cannot honor.
type KeyProbeBalanceRepository interface {
	RefreshKeyProbeProviderBalance(context.Context, int64, int64) (*MatureProvider, error)
}

func (s *ChannelService) KeyProbeBalanceRepository() (KeyProbeBalanceRepository, error) {
	if s != nil {
		if r, ok := s.repo.(KeyProbeBalanceRepository); ok {
			return r, nil
		}
	}
	return nil, infraerrors.ServiceUnavailable("PROVIDER_KEY_PROBE_UNAVAILABLE", "Provider key-probe balance unavailable")
}
