package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func costGuardAccount(t *testing.T, now time.Time, rate float64, held bool) *Account {
	t.Helper()
	c := DefaultUpstreamCostGuardConfig()
	c.Enabled = true
	c.MaxRateMultiplier = 2
	received, fresh := now.Add(-time.Minute), now.Add(5*time.Minute)
	s := UpstreamBillingProbeSnapshot{Status: UpstreamBillingProbeStatusOK, ReceivedAt: &received, FreshUntil: &fresh, Data: map[string]any{
		"cost_guard_scope_verified": true, "observed_at": received.Format(time.RFC3339Nano), "object": "sub2api.key_billing", "schema_version": 1, "billing_scope": "token", "resolved_rate_multiplier": rate, "peak_rate_enabled": false}}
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
			costGuardExtraObject(t, a, UpstreamCostGuardExtraKey)["auto_resume"] = tc.resume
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
				costGuardExtraObject(t, a, UpstreamBillingProbeExtraKey)["fresh_until"] = now.Format(time.RFC3339Nano)
			}},
			{"future", func(a *Account) {
				costGuardExtraObject(t, a, UpstreamBillingProbeExtraKey)["received_at"] = now.Add(time.Hour).Format(time.RFC3339Nano)
			}},
			{"no expiry", func(a *Account) { delete(costGuardExtraObject(t, a, UpstreamBillingProbeExtraKey), "fresh_until") }},
			{"failed cached quote", func(a *Account) { costGuardExtraObject(t, a, UpstreamBillingProbeExtraKey)["status"] = "failed" }},
			{"old upstream observation", func(a *Account) { costGuardData(t, a)["observed_at"] = now.Add(-time.Hour).Format(time.RFC3339Nano) }},
			{"legacy unverified scope", func(a *Account) { delete(costGuardData(t, a), "cost_guard_scope_verified") }},
			{"zero", func(a *Account) { costGuardData(t, a)["resolved_rate_multiplier"] = 0 }},
			{"missing rate", func(a *Account) { delete(costGuardData(t, a), "resolved_rate_multiplier") }},
			{"multi group", func(a *Account) { costGuardData(t, a)["billing_mode"] = "multi_group" }},
			{"unknown schema", func(a *Account) { costGuardData(t, a)["schema_version"] = 3 }},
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
func costGuardExtraObject(t *testing.T, a *Account, key string) map[string]any {
	t.Helper()
	value, ok := a.Extra[key].(map[string]any)
	require.True(t, ok, "fixture extra field %s must be an object", key)
	return value
}

func costGuardData(t *testing.T, a *Account) map[string]any {
	t.Helper()
	data, ok := costGuardExtraObject(t, a, UpstreamBillingProbeExtraKey)["data"].(map[string]any)
	require.True(t, ok, "fixture probe data must be an object")
	return data
}
func TestUpstreamCostGuardPeakAndDisable(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	a := costGuardAccount(t, now, 1.5, false)
	d := costGuardData(t, a)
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
	costGuardExtraObject(t, a, UpstreamCostGuardExtraKey)["enabled"] = false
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

type costGuardRunnerRepo struct {
	*upstreamBillingProbeAccountRepo
	scans   int
	scanErr error
}

func (r *costGuardRunnerRepo) SaveUpstreamCostGuard(context.Context, int64, UpstreamCostGuardConfig, time.Time) (bool, error) {
	return false, nil
}
func (r *costGuardRunnerRepo) ApplyUpstreamCostGuard(context.Context, int64, UpstreamCostGuardVerdict, time.Time) (bool, error) {
	return false, nil
}
func (r *costGuardRunnerRepo) ListUpstreamCostGuardAccounts(context.Context, int64, int) ([]Account, error) {
	r.scans++
	return nil, r.scanErr
}
func TestUpstreamCostGuardSharesLeaderAndErrorsDoNotBlockProbe(t *testing.T) {
	for _, key := range []string{upstreamBillingProbeLeaderLockKey, upstreamBillingProbeLeaderLockKeyAt(time.Now())} {
		t.Run(key, func(t *testing.T) {
			account := &Account{ID: 31, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1, Credentials: map[string]any{"api_key": "test", "base_url": "https://upstream.example"}, Extra: map[string]any{UpstreamBillingProbeEnabledExtraKey: true}}
			base := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{31: account}}
			repo := &costGuardRunnerRepo{upstreamBillingProbeAccountRepo: base, scanErr: errors.New("guard storage failed")}
			upstream := &upstreamBillingProbeHTTPStub{}
			cache := &fakeLeaderLockCache{}
			svc := newUpstreamBillingProbeTestService(base, upstream, &upstreamBillingProbeSettingRepo{})
			svc.accountRepo = repo
			svc.SetLeaderLock(cache, nil)
			peer := newUpstreamBillingProbeTestService(base, upstream, &upstreamBillingProbeSettingRepo{})
			peer.instanceID = "peer"
			peer.SetLeaderLock(cache, nil)
			_, acquired, err := peer.tryAcquireLeaderLock(context.Background(), key)
			require.NoError(t, err)
			require.True(t, acquired)
			require.NoError(t, svc.RunDue(context.Background()))
			require.Zero(t, repo.scans)
			require.Zero(t, upstream.calls.Load())
			require.NoError(t, cache.ReleaseLeaderLock(context.Background(), key, "peer"))
			require.NoError(t, svc.RunDue(context.Background()))
			require.Equal(t, 1, repo.scans)
			require.Equal(t, int64(1), upstream.calls.Load())
			require.Equal(t, int64(1), upstream.balanceCalls.Load())
		})
	}
}
func TestUpstreamCostGuardV1CannotDiscardMultiGroupIdentity(t *testing.T) {
	for _, field := range []string{`,"billing_mode":"multi_group","cost_guard_scope_verified":true`, `,"groups":[{"group_id":1}]`} {
		_, err := parseUpstreamBillingProbeResponse([]byte(`{"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token","group_rate_multiplier":2,"resolved_rate_multiplier":2,"effective_rate_multiplier":2,"peak_rate_enabled":false,"observed_at":"2026-12-06T12:00:00Z"` + field + `}`))
		require.Error(t, err, "v1 must reject ambiguous identity before sanitization")
	}
}

func TestUpstreamCostGuardScopeMarkerIsServerOwned(t *testing.T) {
	data, err := parseUpstreamBillingProbeResponse([]byte(`{"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token","group_rate_multiplier":2,"resolved_rate_multiplier":2,"effective_rate_multiplier":2,"peak_rate_enabled":false,"observed_at":"2026-12-06T12:00:00Z","cost_guard_scope_verified":false}`))
	require.NoError(t, err)
	require.Equal(t, true, data["cost_guard_scope_verified"], "marker is derived from validated schema, never copied from upstream")
}

func TestUpstreamCostGuardFloatingPeakBoundary(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                              string
		base, peak, threshold, hysteresis float64
		held, wantHeld                    bool
		reason                            string
	}{
		{"peak equals ceiling", 0.1, 3, 0.3, 5, false, false, "within_threshold"},
		{"peak equals recovery boundary", 0.1, 3, 0.6, 50, true, false, "within_threshold"},
		{"peak clearly exceeds ceiling", 0.1001, 3, 0.3, 5, false, true, "exceeded_threshold"},
		{"peak clearly exceeds recovery boundary", 0.1001, 3, 0.6, 50, true, true, "awaiting_recovery"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Values pass through JSON maps and are multiplied at runtime by the real
			// peak resolver, rather than compile-time constant arithmetic in the test.
			a := costGuardAccount(t, now, tc.base, tc.held)
			config := costGuardExtraObject(t, a, UpstreamCostGuardExtraKey)
			config["max_rate_multiplier"] = tc.threshold
			config["hysteresis_percent"] = tc.hysteresis
			data := costGuardData(t, a)
			data["peak_rate_enabled"] = true
			data["peak_start"] = "11:00"
			data["peak_end"] = "13:00"
			data["timezone"] = "UTC"
			data["peak_rate_multiplier"] = tc.peak
			got := EvaluateUpstreamCostGuard(a, now)
			require.NotNil(t, got.Rate)
			require.Equal(t, tc.reason, got.Reason)
			require.Equal(t, tc.wantHeld, got.Held)
		})
	}
}
