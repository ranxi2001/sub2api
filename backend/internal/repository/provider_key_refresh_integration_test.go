//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestProviderKeyRefreshDiscardsStaleIdentity(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	accounts := newAccountRepositoryWithSQL(client, integrationDB, nil)
	catalog := &channelRepository{db: integrationDB}
	provider, err := catalog.CreateMatureProvider(ctx, service.MatureProviderInput{
		Name: "stale-refresh-provider", BaseURL: "https://key-refresh.example.com", SiteType: "sub2api", AuthMode: "key",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, catalog.DeleteMatureProvider(context.Background(), provider.ID, provider.Revision))
	})
	const oldKey = "fixture-before-rotation"
	const newKey = "fixture-after-rotation"
	credentials := func(key, url string) map[string]any {
		return map[string]any{"api_key": key, "base_url": url}
	}
	account := mustCreateAccount(t, client, &service.Account{
		Name: "stale-refresh-member", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: credentials(oldKey, provider.BaseURL+"/v1"),
	})
	t.Cleanup(func() { require.NoError(t, client.Account.DeleteOneID(account.ID).Exec(context.Background())) })
	require.NoError(t, accounts.AttachProviderAccount(ctx, provider.ID, account.ID))

	start := time.Now().UTC().Truncate(time.Second)
	observation := func(key, group string, balance float64, checkedAt time.Time) service.ProviderKeyObservation {
		return service.ProviderKeyObservation{
			KeyDigest: service.ProviderObservationDigest(key, provider.BaseURL), SiteType: service.ProviderSiteSub2API,
			Group: group, Balance: &balance, BalanceScope: service.ProviderBalanceWallet, CheckedAt: checkedAt,
		}
	}
	save := func(observed service.ProviderKeyObservation) service.ProviderMetrics {
		t.Helper()
		saved, err := catalog.SaveProviderKeyRefresh(ctx, provider, provider.SiteType, map[int64]service.ProviderKeyObservation{
			account.ID: observed,
		}, "")
		require.NoError(t, err)
		return saved.Metrics
	}
	first := save(observation(oldKey, "old", 5, start))
	require.NotNil(t, first.Balance)
	require.Equal(t, 5.0, *first.Balance)
	require.NoError(t, client.Account.UpdateOneID(account.ID).SetCredentials(credentials(newKey, provider.BaseURL+"/v1/")).Exec(ctx))

	current := observation(newKey, "current", 42, start.Add(time.Second))
	require.Equal(t, current.Balance, save(current).Balance)
	delayed := observation(oldKey, "late old key", 3, start.Add(2*time.Second))
	require.Equal(t, current.Balance, save(delayed).Balance, "a late old-key probe must preserve the new observation")
	members, err := accounts.ListProviderMembers(ctx, []int64{provider.ID})
	require.NoError(t, err)
	require.Len(t, members, 1)
	require.NotNil(t, members[0].Observation)
	require.Equal(t, "current", members[0].Observation.Group)

	require.NoError(t, client.Account.UpdateOneID(account.ID).SetCredentials(credentials(newKey, "https://different.example.com/v1")).Exec(ctx))
	previousAddress := observation(newKey, "late old address", 2, start.Add(3*time.Second))
	require.Nil(t, save(previousAddress).Balance)
	var group string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT observation->>'group' FROM provider_accounts WHERE account_id=$1`, account.ID).Scan(&group))
	require.Equal(t, "current", group, "an observation from the prior address must not be written")
}
