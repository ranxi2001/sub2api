package service

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestAIOpsEmergencyScopeAndPolicy(t *testing.T) {
	now := time.Now()
	scope := AIOpsScope{GroupID: 2, Model: "gpt-test", Start: now.Add(-time.Minute), End: now}
	require.True(t, scope.Valid(now))
	scope.End = now.Add(time.Hour)
	require.False(t, scope.Valid(now))
	p := AIOpsFallbackPolicy{GroupID: 2, Model: "gpt-test", Mode: "automatic", Backups: []AIOpsBackup{{AccountID: 3, Revision: 2}}, MinErrors: 3, ConfirmationSeconds: 30, CooldownSeconds: 300, DailyLimit: 10}
	require.True(t, p.Valid())
	p.Backups = append(p.Backups, p.Backups[0])
	require.False(t, p.Valid())
	p.Backups = nil
	require.False(t, p.Valid())
	p.Mode = "observe"
	require.True(t, p.Valid())
}
func TestAIOpsEmergencyRejectsMissingExpiredAndExhaustedBalance(t *testing.T) {
	now := time.Now()
	until := now.Add(time.Hour)
	a := &Account{Type: AccountTypeAPIKey, Extra: map[string]any{}}
	require.Equal(t, "balance_unconfirmed", EmergencyBackupBalance(a, now))
	snapshot := &UpstreamBillingProbeSnapshot{Status: "ok", Balance: &UpstreamBalanceSnapshot{Status: "ok", ReceivedAt: &now, FreshUntil: &until, Data: map[string]any{"remaining": 2.0, "unit": "USD", "is_valid": true}}}
	a.Extra[UpstreamBillingProbeExtraKey] = snapshot
	require.Empty(t, EmergencyBackupBalance(a, now))
	snapshot.Balance.Data["remaining"] = -1.0
	require.Equal(t, "balance_exhausted", EmergencyBackupBalance(a, now))
	snapshot.Balance.Data["remaining"] = 2.0
	require.Equal(t, "balance_unconfirmed", EmergencyBackupBalance(a, until.Add(time.Second)))
}

func TestAIOpsEmergencyAccountBalanceInvalidFlagBlocksOpening(t *testing.T) {
	now := time.Now()
	until := now.Add(time.Hour)
	a := &Account{Type: AccountTypeAPIKey, Extra: map[string]any{UpstreamBillingProbeExtraKey: &UpstreamBillingProbeSnapshot{Status: "ok", Balance: &UpstreamBalanceSnapshot{Status: "ok", ReceivedAt: &now, FreshUntil: &until, Data: map[string]any{"remaining": 200.0, "unit": "USD", "is_valid": false}}}}}
	require.Equal(t, "balance_exhausted", EmergencyBackupBalance(a, now))
}
