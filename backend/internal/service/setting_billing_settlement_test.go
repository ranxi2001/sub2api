//go:build unit

package service

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestBillingSettlementSettingsAreIsolatedFromDisplayAndPayment(t *testing.T) {
	repo := &billingSettlementRepoStub{values: map[string]string{
		SettingKeyModelPlazaUSDToCNYRate: "8.1",
		SettingSubscriptionUSDToCNYRate:  "7.3",
		SettingBalanceRechargeMult:       "1.5",
	}}
	svc := NewSettingService(repo, &config.Config{})
	read := func(want BillingSettlementConfig) {
		t.Helper()
		stored, err := svc.ReadBillingSettlement(t.Context())
		require.NoError(t, err)
		require.Equal(t, want, stored)
		require.Equal(t, want, svc.GetBillingSettlement(t.Context()))
		pub, err := svc.GetPublicSettings(t.Context())
		require.NoError(t, err)
		require.Equal(t, want.Currency, pub.BillingSettlementCurrency)
		data, err := svc.GetPublicSettingsForInjection(t.Context())
		require.NoError(t, err)
		require.Equal(t, want.Currency, data.(*PublicSettingsInjectionPayload).BillingSettlementCurrency)
	}
	read(BillingSettlementConfig{Currency: "USD"})
	for _, want := range []BillingSettlementConfig{
		{Currency: "CNY", USDToCNYRate: 0.000001},
		{Currency: "CNY", USDToCNYRate: 7.24},
		{Currency: "CNY", USDToCNYRate: 1_000_000},
		{Currency: "USD", USDToCNYRate: 6.75},
	} {
		stillCurrent := svc.GetBillingSettlement(t.Context())
		wasPublished := false
		svc.SetOnUpdateCallback(func() {
			wasPublished = true
			require.Equal(t, want, svc.GetBillingSettlement(t.Context()))
		})
		repo.writeErr = errors.New("database write failed")
		require.ErrorIs(t, svc.UpdateBillingSettlement(t.Context(), want), repo.writeErr)
		require.False(t, wasPublished)
		require.Equal(t, stillCurrent, svc.GetBillingSettlement(t.Context()))
		repo.writeErr = nil
		require.NoError(t, svc.UpdateBillingSettlement(t.Context(), want))
		require.True(t, wasPublished)
		read(want)
	}
	require.Equal(t, "8.1", repo.values[SettingKeyModelPlazaUSDToCNYRate])
	require.Equal(t, "7.3", repo.values[SettingSubscriptionUSDToCNYRate])
	require.Equal(t, "1.5", repo.values[SettingBalanceRechargeMult])
}

func TestBillingSettlementRejectsInvalidCurrencyAndRate(t *testing.T) {
	repo := &billingSettlementRepoStub{values: map[string]string{}}
	svc := NewSettingService(repo, &config.Config{})
	for _, test := range []struct {
		name string
		cfg  BillingSettlementConfig
	}{
		{"missing currency", BillingSettlementConfig{USDToCNYRate: 7.2}},
		{"unsupported currency", BillingSettlementConfig{Currency: "EUR", USDToCNYRate: 7.2}},
		{"CNY zero rate", BillingSettlementConfig{Currency: "CNY"}},
		{"negative rate", BillingSettlementConfig{Currency: "USD", USDToCNYRate: -1}},
		{"below minimum rate", BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 0.0000009}},
		{"above maximum rate", BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 1_000_001}},
		{"nan rate", BillingSettlementConfig{Currency: "CNY", USDToCNYRate: math.NaN()}},
		{"infinite rate", BillingSettlementConfig{Currency: "CNY", USDToCNYRate: math.Inf(1)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.Error(t, svc.UpdateBillingSettlement(t.Context(), test.cfg))
			require.Empty(t, repo.values)
		})
	}
}

func TestBillingSettlementReloadUsesOnlyValidStoredSettings(t *testing.T) {
	repo := &billingSettlementRepoStub{values: map[string]string{}}
	writing := NewSettingService(repo, &config.Config{})
	reading := NewSettingService(repo, &config.Config{})
	want := BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 7.24}
	require.NoError(t, writing.UpdateBillingSettlement(t.Context(), want))
	stored, err := reading.ReadBillingSettlement(t.Context())
	require.NoError(t, err)
	require.Equal(t, want, stored)

	repo.values[SettingKeyBillingSettlement] = `{"billing_settlement_currency":"CNY","billing_usd_to_cny_rate":0}`
	_, err = reading.ReadBillingSettlement(t.Context())
	require.ErrorContains(t, err, "requires a positive USD to CNY rate")
	require.Equal(t, want, reading.GetBillingSettlement(t.Context()))
}

type billingSettlementRepoStub struct {
	SettingRepository
	values   map[string]string
	writeErr error
}

func (r *billingSettlementRepoStub) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	vals := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, ok := r.values[key]; ok {
			vals[key] = value
		}
	}
	return vals, nil
}

func (r *billingSettlementRepoStub) SetMultiple(_ context.Context, values map[string]string) error {
	if r.writeErr != nil {
		return r.writeErr
	}
	for key, value := range values {
		r.values[key] = value
	}
	return nil
}
