package service

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func costGuardAccount(t *testing.T, now time.Time, rate float64, held bool) *Account {
	t.Helper()
	c := DefaultUpstreamCostGuardConfig()
	c.Enabled = true
	c.MaxRateMultiplier = 2
	received, fresh := now.Add(-time.Minute), now.Add(5*time.Minute)
	s := UpstreamBillingProbeSnapshot{Status: UpstreamBillingProbeStatusOK, ReceivedAt: &received, FreshUntil: &fresh, Data: map[string]any{
		"observed_at": received.Format(time.RFC3339Nano), "object": "sub2api.key_billing", "schema_version": 1, "billing_scope": "token", "resolved_rate_multiplier": rate, "peak_rate_enabled": false}}
	raw, err := json.Marshal(map[string]any{UpstreamCostGuardExtraKey: c, UpstreamCostGuardStateExtraKey: UpstreamCostGuardVerdict{Held: held}, UpstreamBillingProbeEnabledExtraKey: true, UpstreamBillingProbeExtraKey: s})
	require.NoError(t, err)
	var extra map[string]any
	require.NoError(t, json.Unmarshal(raw, &extra))
	return &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Extra: extra, UpdatedAt: now}
}
func TestUpstreamCostGuardThresholdHysteresisOwnership(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                   string
		rate                   float64
		held, resume, expected bool
		reason                 string
	}{
		{"trip", 2.01, false, true, true, "exceeded_threshold"}, {"equal allowed", 2, false, true, false, "within_threshold"},
		{"hysteresis", 1.95, true, true, true, "awaiting_recovery"}, {"recover boundary", 1.9, true, true, false, "within_threshold"},
		{"manual release only", 1, true, false, true, "awaiting_recovery"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := costGuardAccount(t, now, tc.rate, tc.held)
			a.Extra[UpstreamCostGuardExtraKey].(map[string]any)["auto_resume"] = tc.resume
			v := EvaluateUpstreamCostGuard(a, now)
			require.Equal(t, tc.expected, v.Held)
			require.Equal(t, tc.reason, v.Reason)
			a.Extra[UpstreamCostGuardStateExtraKey] = v
			require.Equal(t, !v.Held, a.IsSchedulable())
			a.Schedulable = false
			v.Held = false
			a.Extra[UpstreamCostGuardStateExtraKey] = v
			require.False(t, a.IsSchedulable(), "releasing guard cannot undo manual/quality pause")
			a.Schedulable = true
			a.PerformancePaused = true
			require.False(t, a.IsSchedulable())
		})
	}
}
func TestUpstreamCostGuardUnknownCannotPauseOrRecover(t *testing.T) {
	now := time.Now().UTC()
	for _, held := range []bool{false, true} {
		for _, tc := range []struct {
			name   string
			mutate func(*Account)
		}{
			{"missing", func(a *Account) { delete(a.Extra, UpstreamBillingProbeExtraKey) }},
			{"provider", func(a *Account) { a.Extra[UpstreamBillingProviderExtraKey] = "new_api" }},
			{"disabled probe", func(a *Account) { a.Extra[UpstreamBillingProbeEnabledExtraKey] = false }},
			{"expired", func(a *Account) {
				a.Extra[UpstreamBillingProbeExtraKey].(map[string]any)["fresh_until"] = now.Format(time.RFC3339Nano)
			}},
			{"future", func(a *Account) {
				a.Extra[UpstreamBillingProbeExtraKey].(map[string]any)["received_at"] = now.Add(time.Hour).Format(time.RFC3339Nano)
			}},
			{"no expiry", func(a *Account) { delete(a.Extra[UpstreamBillingProbeExtraKey].(map[string]any), "fresh_until") }},
			{"failed cached quote", func(a *Account) { a.Extra[UpstreamBillingProbeExtraKey].(map[string]any)["status"] = "failed" }},
			{"old upstream observation", func(a *Account) { costGuardData(a)["observed_at"] = now.Add(-time.Hour).Format(time.RFC3339Nano) }},
			{"zero", func(a *Account) { costGuardData(a)["resolved_rate_multiplier"] = 0 }},
			{"missing rate", func(a *Account) { delete(costGuardData(a), "resolved_rate_multiplier") }},
			{"multi group", func(a *Account) { costGuardData(a)["billing_mode"] = "multi_group" }},
			{"unknown schema", func(a *Account) { costGuardData(a)["schema_version"] = 3 }},
			{"unsupported", func(a *Account) { a.Type = AccountTypeOAuth }},
		} {
			t.Run(tc.name+map[bool]string{true: " held", false: " clear"}[held], func(t *testing.T) {
				a := costGuardAccount(t, now, 3, held)
				fallback := 0.1
				a.RateMultiplier = &fallback
				tc.mutate(a)
				v := EvaluateUpstreamCostGuard(a, now)
				require.Equal(t, "inconclusive", v.Status)
				require.Equal(t, held, v.Held)
			})
		}
	}
}
func costGuardData(a *Account) map[string]any {
	return a.Extra[UpstreamBillingProbeExtraKey].(map[string]any)["data"].(map[string]any)
}
func TestUpstreamCostGuardPeakAndDisable(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	a := costGuardAccount(t, now, 1.5, false)
	d := costGuardData(a)
	d["peak_rate_enabled"] = true
	d["peak_start"] = "11:00"
	d["peak_end"] = "13:00"
	d["timezone"] = "UTC"
	d["peak_rate_multiplier"] = 2
	require.True(t, EvaluateUpstreamCostGuard(a, now).Held)
	d["peak_start"] = "13:00"
	d["peak_end"] = "14:00"
	require.False(t, EvaluateUpstreamCostGuard(a, now).Held)
	a.Extra[UpstreamCostGuardStateExtraKey] = UpstreamCostGuardVerdict{Held: true}
	a.Extra[UpstreamCostGuardExtraKey].(map[string]any)["enabled"] = false
	v := EvaluateUpstreamCostGuard(a, now)
	require.False(t, v.Held)
	require.Equal(t, "disabled", v.Status)
}
func TestUpstreamCostGuardStrictConfiguration(t *testing.T) {
	for _, raw := range []string{`null`, `{"enabled":true}`, `{"enabled":true,"max_rate_multiplier":0}`, `{"held":true}`, `{"enabled":true,"max_rate_multiplier":2,"hysteresis_percent":0}`, `{"mode":"selling_price"}`, `{} {}`} {
		_, err := DecodeUpstreamCostGuardConfig([]byte(raw))
		require.Error(t, err, raw)
	}
	cfg, err := DecodeUpstreamCostGuardConfig([]byte(`{"enabled":true,"max_rate_multiplier":2}`))
	require.NoError(t, err)
	require.Equal(t, 5.0, cfg.HysteresisPercent)
	require.False(t, EvaluateUpstreamCostGuard(&Account{}, time.Now()).Held)
}
