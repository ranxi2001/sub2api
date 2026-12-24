//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// A key_probe provider has no console credential: its balance must be derived
// from the billing-probe snapshots of the accounts bound to its linked
// channel, following the patrol rules (fresh <= 2h, divergent fresh readings
// resolve to the lowest, nothing fresh means unknown — never zero).
func TestMatureProviderKeyProbeBalanceDerivation(t *testing.T) {
	repo := &channelRepository{db: integrationDB}
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	balanceSnapshot := func(status string, received time.Time, data string) string {
		return fmt.Sprintf(`{"upstream_billing_probe":{"status":"ok","balance":{"status":%q,"received_at":%q,"data":%s}}}`,
			status, received.UTC().Format(time.RFC3339Nano), data)
	}
	insertAccount := func(extra string) int64 {
		t.Helper()
		var id int64
		require.NoError(t, integrationDB.QueryRowContext(ctx,
			`INSERT INTO accounts(name,platform,type,status,extra) VALUES($1,'openai','apikey','active',$2::jsonb) RETURNING id`,
			"keyprobe-fixture-"+suffix, extra).Scan(&id))
		t.Cleanup(func() {
			_, _ = integrationDB.ExecContext(ctx, `DELETE FROM upstream_channel_bindings WHERE account_id=$1`, id)
			_, _ = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, id)
		})
		return id
	}
	createProvider := func() (*service.MatureProvider, int64) {
		t.Helper()
		p, err := repo.CreateMatureProvider(ctx, service.MatureProviderInput{
			Name: "KeyProbe " + suffix, SiteType: "sub2api",
			BaseURL: "https://upstream.example.com", AuthMode: service.MatureProviderAuthModeKeyProbe,
		})
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = integrationDB.ExecContext(ctx, `DELETE FROM mature_providers WHERE id=$1`, p.ID) })
		var channelID int64
		require.NoError(t, integrationDB.QueryRowContext(ctx,
			`SELECT channel_id FROM provider_profit_links WHERE provider_id=$1`, p.ID).Scan(&channelID))
		return p, channelID
	}
	bind := func(accountID, channelID int64) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx,
			`INSERT INTO upstream_channel_bindings(account_id,channel_id,revision) VALUES($1,$2,1)`, accountID, channelID)
		require.NoError(t, err)
	}

	now := time.Now()
	qqWallet := insertAccount(balanceSnapshot("ok", now.Add(-10*time.Minute), `{"remaining":11000,"unit":"CNY"}`))
	gmailWallet := insertAccount(balanceSnapshot("ok", now.Add(-5*time.Minute), `{"remaining":3700,"unit":"CNY"}`))
	stale := insertAccount(balanceSnapshot("ok", now.Add(-3*time.Hour), `{"remaining":999,"unit":"CNY"}`))
	failed := insertAccount(balanceSnapshot("failed", now.Add(-5*time.Minute), `{"remaining":1,"unit":"CNY"}`))

	provider, channelID := createProvider()
	for _, id := range []int64{qqWallet, gmailWallet, stale, failed} {
		bind(id, channelID)
	}

	derived, err := repo.RefreshKeyProbeProviderBalance(ctx, provider.ID, provider.Revision)
	require.NoError(t, err)
	require.Equal(t, "connected", derived.Status)
	require.NotNil(t, derived.Metrics.Balance, "divergent sub-wallets must resolve to the lowest fresh reading")
	require.InDelta(t, 3700, *derived.Metrics.Balance, 1e-9)
	require.Equal(t, "CNY", derived.Metrics.Currency)
	require.NotNil(t, derived.ObservedAt)
	require.WithinDuration(t, now.Add(-5*time.Minute), *derived.ObservedAt, 2*time.Second)
	require.Empty(t, derived.LastError)

	links, err := repo.ListProviderProfitLinks(ctx, 1, 100)
	require.NoError(t, err)
	found := false
	for _, item := range links.Items {
		if item.ProviderID == provider.ID {
			found = true
			// The profit projection identifies key_probe providers via
			// auth_mode; the balance value itself stays on the provider
			// record (asserted above) and out of this projection.
			require.Equal(t, service.MatureProviderAuthModeKeyProbe, item.AuthMode)
		}
	}
	require.True(t, found, "key_probe provider must appear in the profit provider list")

	_, err = repo.RefreshKeyProbeProviderBalance(ctx, provider.ID, provider.Revision)
	require.ErrorIs(t, err, service.ErrMatureProviderConflict, "a stale revision must not overwrite a newer derivation")

	// A linked channel with no member snapshots at all: balance stays unknown.
	empty, _ := createProvider()
	derived, err = repo.RefreshKeyProbeProviderBalance(ctx, empty.ID, empty.Revision)
	require.NoError(t, err)
	require.Equal(t, "unknown", derived.Status)
	require.Nil(t, derived.Metrics.Balance)
	require.Nil(t, derived.ObservedAt)
	require.Equal(t, service.KeyProbeBalanceNoSnapshot, derived.LastError)

	// Token-mode providers must not enter the derivation path.
	tokenProvider, err := repo.CreateMatureProvider(ctx, service.MatureProviderInput{
		Name: "TokenMode " + suffix, SiteType: "sub2api",
		BaseURL: "https://upstream.example.com", AuthMode: "token",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM mature_providers WHERE id=$1`, tokenProvider.ID)
	})
	_, err = repo.RefreshKeyProbeProviderBalance(ctx, tokenProvider.ID, tokenProvider.Revision)
	require.ErrorIs(t, err, service.ErrMatureProviderValidation)
}
