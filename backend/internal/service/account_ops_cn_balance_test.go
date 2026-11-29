package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func opsCNFixture(t *testing.T, now time.Time) (*Account, cnBalanceObservation) {
	t.Helper()
	a := newDeepSeekBalanceProbeAccount()
	a.Credentials["base_url"] = DefaultDeepseekBaseURL
	value := 0.0
	o := cnBalanceObservation{Identity: opsAccountIdentity(a), Status: "ok", ObservedAt: now.Add(-time.Minute), FreshUntil: now.Add(time.Minute), Balance: &value, Currency: "CNY", Available: true}
	return a, o
}

func opsSetCNObservation(t *testing.T, a *Account, o cnBalanceObservation) {
	t.Helper()
	// Match the JSONB representation returned by the repository, including zero.
	raw, err := json.Marshal(o)
	require.NoError(t, err)
	var stored any
	require.NoError(t, json.Unmarshal(raw, &stored))
	if a.Extra == nil {
		a.Extra = map[string]any{}
	}
	a.Extra[cnExtraKey(a.Platform, cnBalanceExtraSuffixObservation)] = stored
}

func TestAccountOpsCNBalanceNativeThresholdAndReadPurity(t *testing.T) {
	now := time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)
	a, o := opsCNFixture(t, now)
	opsSetCNObservation(t, a, o)
	a.Extra[UpstreamBillingProbeExtraKey] = &UpstreamBillingProbeSnapshot{Status: "unsupported"}
	before, err := json.Marshal(a)
	require.NoError(t, err)
	sender := &accountOpsSenderStub{}
	svc := NewAccountOpsService(&accountOpsSettingsStub{}, &accountOpsRepoStub{}, sender)
	cfg := AccountOpsConfig{BalanceThresholds: []AccountOpsBalanceRule{{AccountID: a.ID, Enabled: true, Threshold: 0, Unit: "CNY"}}}
	item := opsBalanceAccount(a, now)
	require.Equal(t, "ok", item.BalanceStatus)
	require.Equal(t, "CNY", item.Unit)
	require.NotNil(t, item.Balance)
	require.Zero(t, *item.Balance)
	require.Equal(t, o.ObservedAt, *item.ReceivedAt)
	e, state := svc.assessThreshold(context.Background(), a, "balance_threshold", cfg, now)
	require.Equal(t, "active", state)
	require.Equal(t, "CNY", e.Details.Unit)
	message := svc.notificationMessage(e)
	require.Contains(t, message.plain, "0 CNY")
	require.NotContains(t, message.plain, "$")
	cfg.BalanceThresholds[0].Unit = "USD"
	_, state = svc.assessThreshold(context.Background(), a, "balance_threshold", cfg, now)
	require.Equal(t, "suppressed", state, "CNY must never satisfy an existing USD rule")
	cfg.BalanceThresholds[0].Unit = "CNY"
	positive := 1.0
	o.Balance = &positive
	opsSetCNObservation(t, a, o)
	_, state = svc.assessThreshold(context.Background(), a, "balance_threshold", cfg, now)
	require.Equal(t, "resolved", state)
	o.Balance = item.Balance
	opsSetCNObservation(t, a, o)
	after, err := json.Marshal(a)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
	require.Zero(t, sender.calls)
}

func TestAccountOpsCNBalanceRejectsUnusableObservation(t *testing.T) {
	now := time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, status string
		change       func(*Account, *cnBalanceObservation)
	}{
		{"expired", "stale", func(a *Account, o *cnBalanceObservation) { o.FreshUntil = now }},
		{"missing expiry", "stale", func(a *Account, o *cnBalanceObservation) { o.FreshUntil = time.Time{} }},
		{"future", "unknown", func(a *Account, o *cnBalanceObservation) { o.ObservedAt = now.Add(time.Second) }},
		{"missing time", "unknown", func(a *Account, o *cnBalanceObservation) { o.ObservedAt = time.Time{} }},
		{"failed", "failed", func(a *Account, o *cnBalanceObservation) { o.Status = "failed" }},
		{"unavailable", "failed", func(a *Account, o *cnBalanceObservation) { o.Available = false }},
		{"missing amount", "unknown", func(a *Account, o *cnBalanceObservation) { o.Balance = nil }},
		{"missing currency", "unknown", func(a *Account, o *cnBalanceObservation) { o.Currency = "" }},
		{"rotated key", "unknown", func(a *Account, o *cnBalanceObservation) { a.Credentials["api_key"] = "rotated-fixture" }},
		{"custom endpoint", "unknown", func(a *Account, o *cnBalanceObservation) { a.Credentials["base_url"] = "https://relay.invalid" }},
		{"coding", "unknown", func(a *Account, o *cnBalanceObservation) { a.Credentials["account_mode"] = AccountModeCoding }},
		{"OAuth", "unknown", func(a *Account, o *cnBalanceObservation) { a.Type = AccountTypeOAuth }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, o := opsCNFixture(t, now)
			tc.change(a, &o)
			opsSetCNObservation(t, a, o)
			item := opsBalanceAccount(a, now)
			require.Equal(t, tc.status, item.BalanceStatus)
			require.Nil(t, item.Balance)
			require.Nil(t, item.balanceInUnit("CNY"))
			if tc.status == "stale" {
				require.NotNil(t, item.LastKnownBalance)
				require.Zero(t, *item.LastKnownBalance)
			}
		})
	}
	a, _ := opsCNFixture(t, now)
	a.Extra = map[string]any{"deepseek_balance": 0.0, "deepseek_balance_currency": "CNY", "deepseek_balance_updated_at": now.Format(time.RFC3339)}
	require.Nil(t, opsBalanceAccount(a, now).Balance, "legacy snapshots cannot prove freshness or latest query success")
	a.Extra = map[string]any{"deepseek_balance_observation": map[string]any{"identity": opsAccountIdentity(a), "status": "ok", "balance": "invalid"}}
	require.Nil(t, opsBalanceAccount(a, now).Balance)
}

func TestAccountOpsCNBalanceBillingPrecedence(t *testing.T) {
	now := time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)
	a, o := opsCNFixture(t, now)
	opsSetCNObservation(t, a, o)
	until := now.Add(time.Hour)
	b := &UpstreamBalanceSnapshot{Status: "ok", ReceivedAt: &now, FreshUntil: &until, Data: map[string]any{"remaining": 8.0, "unit": "USD"}}
	a.Extra[UpstreamBillingProbeExtraKey] = &UpstreamBillingProbeSnapshot{Status: "ok", Balance: b}
	item := opsBalanceAccount(a, now)
	require.Equal(t, "USD", item.Unit)
	require.Equal(t, 8.0, *item.Balance)
	b.Data["remaining"] = 0.0
	require.Zero(t, *opsBalanceAccount(a, now).Balance, "valid upstream zero wins")
	b.Data["unlimited"] = true
	require.Nil(t, opsBalanceAccount(a, now).Balance, "valid unlimited billing is authoritative")
	delete(b.Data, "unlimited")
	b.Status = "failed"
	require.Equal(t, "CNY", opsBalanceAccount(a, now).Unit)
	b.Status = "ok"
	b.FreshUntil = &now
	require.Equal(t, "CNY", opsBalanceAccount(a, now).Unit)
}

func TestAccountOpsCNBalancePreservesProbeEnabled(t *testing.T) {
	now := time.Now().UTC()
	for _, enabled := range []bool{true, false} {
		for _, status := range []string{"ok", "stale", "failed"} {
			a, o := opsCNFixture(t, now)
			if status == "stale" {
				o.FreshUntil = now
			}
			if status == "failed" {
				o.Status = "failed"
			}
			opsSetCNObservation(t, a, o)
			a.Extra[UpstreamBillingProbeEnabledExtraKey] = enabled
			item := opsBalanceAccount(a, now)
			require.Equal(t, status, item.BalanceStatus)
			require.Equal(t, enabled, item.ProbeEnabled)
		}
	}
}

func TestCNBalanceObservationCapturesEffectiveHorizonAndKimiEligibility(t *testing.T) {
	now := time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)
	a, _ := opsCNFixture(t, now)
	a.Platform = PlatformKimi
	a.Credentials["base_url"] = DefaultKimiPayGBaseURL
	cfg := &config.Config{}
	cfg.Gateway.CNProviders.BalanceCheckIntervalMinutes = 3
	svc := &CNProviderBalanceService{cfg: cfg}
	o := svc.balanceObservation(a, &CNProviderBalanceResult{Success: true, Available: true, Balance: 2, Currency: "CNY"}, now)
	opsSetCNObservation(t, a, o)
	cfg.Gateway.CNProviders.BalanceCheckIntervalMinutes = 60
	require.Equal(t, "ok", opsBalanceAccount(a, now.Add(5*time.Minute)).BalanceStatus)
	require.Equal(t, "stale", opsBalanceAccount(a, now.Add(6*time.Minute)).BalanceStatus)
	a.Credentials["base_url"] = "https://api.moonshot.ai/v1"
	require.False(t, cnBalanceObservationEligible(a), "the existing CN query cannot establish a Moonshot AI wallet")
}
