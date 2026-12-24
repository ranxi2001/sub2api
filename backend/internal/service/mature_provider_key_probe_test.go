package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func keyProbeValidInput() MatureProviderInput {
	return MatureProviderInput{
		Name:     "Key Probe Fixture",
		SiteType: "sub2api",
		BaseURL:  "https://upstream.example.com",
		AuthMode: MatureProviderAuthModeKeyProbe,
	}
}

func TestValidateMatureProviderInputKeyProbe(t *testing.T) {
	t.Run("sub2api without any credential fields passes", func(t *testing.T) {
		in := keyProbeValidInput()
		require.NoError(t, ValidateMatureProviderInput(&in))
		require.Equal(t, MatureProviderAuthModeKeyProbe, in.AuthMode)
	})
	t.Run("account and user id stay optional", func(t *testing.T) {
		in := keyProbeValidInput()
		in.Account, in.UserID = "ops@example.com", "42"
		require.NoError(t, ValidateMatureProviderInput(&in))
	})
	t.Run("newapi is rejected", func(t *testing.T) {
		in := keyProbeValidInput()
		in.SiteType = "newapi"
		require.ErrorIs(t, ValidateMatureProviderInput(&in), ErrMatureProviderValidation)
	})
	t.Run("existing modes keep their rules", func(t *testing.T) {
		in := keyProbeValidInput()
		in.AuthMode = "password"
		require.ErrorIs(t, ValidateMatureProviderInput(&in), ErrMatureProviderValidation, "password mode still requires an account")
		in.Account = "ops@example.com"
		require.NoError(t, ValidateMatureProviderInput(&in))
		in.AuthMode = "token"
		in.Account = ""
		require.NoError(t, ValidateMatureProviderInput(&in))
		in.AuthMode = "carrier-pigeon"
		require.ErrorIs(t, ValidateMatureProviderInput(&in), ErrMatureProviderValidation)
	})
}

func keyProbeSample(balance float64, age time.Duration, now time.Time) KeyProbeBalanceSample {
	return KeyProbeBalanceSample{Balance: balance, ReceivedAt: now.Add(-age), Currency: "CNY"}
}

func TestDeriveKeyProbeBalance(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	t.Run("no samples is unknown, not zero", func(t *testing.T) {
		balance, observedAt, _ := DeriveKeyProbeBalance(nil, now)
		require.Nil(t, balance)
		require.Nil(t, observedAt)
	})
	t.Run("only stale snapshots is unknown", func(t *testing.T) {
		balance, observedAt, _ := DeriveKeyProbeBalance([]KeyProbeBalanceSample{
			keyProbeSample(500, 3*time.Hour, now),
		}, now)
		require.Nil(t, balance)
		require.Nil(t, observedAt)
	})
	t.Run("single fresh snapshot wins", func(t *testing.T) {
		balance, observedAt, currency := DeriveKeyProbeBalance([]KeyProbeBalanceSample{
			keyProbeSample(123.5, 20*time.Minute, now),
		}, now)
		require.NotNil(t, balance)
		require.InDelta(t, 123.5, *balance, 1e-9)
		require.True(t, observedAt.Equal(now.Add(-20*time.Minute)))
		require.Equal(t, "CNY", currency)
	})
	t.Run("same wallet drift takes the newest reading", func(t *testing.T) {
		balance, observedAt, _ := DeriveKeyProbeBalance([]KeyProbeBalanceSample{
			keyProbeSample(1000, 50*time.Minute, now),
			keyProbeSample(990, 10*time.Minute, now),
		}, now)
		require.NotNil(t, balance)
		require.InDelta(t, 990, *balance, 1e-9)
		require.True(t, observedAt.Equal(now.Add(-10*time.Minute)))
	})
	t.Run("divergent fresh readings take the lowest (several sub-wallets)", func(t *testing.T) {
		// One upstream login, two key wallets: qq ~11000 and gmail ~3700.
		balance, observedAt, _ := DeriveKeyProbeBalance([]KeyProbeBalanceSample{
			keyProbeSample(11000, 10*time.Minute, now),
			keyProbeSample(3700, 5*time.Minute, now),
			keyProbeSample(10950, 30*time.Minute, now),
		}, now)
		require.NotNil(t, balance)
		require.InDelta(t, 3700, *balance, 1e-9)
		require.True(t, observedAt.Equal(now.Add(-5*time.Minute)))
	})
	t.Run("divergence outside the fresh window does not force the minimum", func(t *testing.T) {
		balance, _, _ := DeriveKeyProbeBalance([]KeyProbeBalanceSample{
			keyProbeSample(100, 90*time.Minute, now), // fresh (<2h) but not recent (<1h)
			keyProbeSample(5000, 10*time.Minute, now),
		}, now)
		require.NotNil(t, balance)
		require.InDelta(t, 5000, *balance, 1e-9)
	})
	t.Run("future timestamps beyond clock skew are ignored", func(t *testing.T) {
		balance, _, _ := DeriveKeyProbeBalance([]KeyProbeBalanceSample{
			{Balance: 42, ReceivedAt: now.Add(time.Hour)},
			keyProbeSample(777, 15*time.Minute, now),
		}, now)
		require.NotNil(t, balance)
		require.InDelta(t, 777, *balance, 1e-9)
	})
}

func TestKeyProbeSampleFromSnapshot(t *testing.T) {
	received := time.Date(2026, 12, 24, 11, 30, 0, 0, time.UTC)
	snap := func(status string, data map[string]any) *UpstreamBalanceSnapshot {
		return &UpstreamBalanceSnapshot{Status: status, ReceivedAt: &received, Data: data}
	}
	t.Run("ok wallet snapshot", func(t *testing.T) {
		sample, ok := KeyProbeSampleFromSnapshot(snap("ok", map[string]any{"remaining": 88.25, "unit": "usd"}))
		require.True(t, ok)
		require.InDelta(t, 88.25, sample.Balance, 1e-9)
		require.Equal(t, "USD", sample.Currency)
		require.True(t, sample.ReceivedAt.Equal(received))
	})
	t.Run("failed and unsupported snapshots yield nothing", func(t *testing.T) {
		for _, status := range []string{"failed", "unsupported", ""} {
			_, ok := KeyProbeSampleFromSnapshot(snap(status, map[string]any{"remaining": 1.0}))
			require.False(t, ok, status)
		}
	})
	t.Run("unlimited headroom is not a wallet balance", func(t *testing.T) {
		_, ok := KeyProbeSampleFromSnapshot(snap("ok", map[string]any{"unlimited": true}))
		require.False(t, ok)
	})
	t.Run("missing or non-numeric remaining yields nothing", func(t *testing.T) {
		_, ok := KeyProbeSampleFromSnapshot(snap("ok", map[string]any{"unit": "USD"}))
		require.False(t, ok)
		_, ok = KeyProbeSampleFromSnapshot(snap("ok", map[string]any{"remaining": "88"}))
		require.False(t, ok)
		_, ok = KeyProbeSampleFromSnapshot(nil)
		require.False(t, ok)
	})
}
