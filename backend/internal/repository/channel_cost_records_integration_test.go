//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestChannelCostLedgerPersistenceIdempotencyAndHistoricalNames(t *testing.T) {
	ctx := context.Background()
	db, _ := newImageUpgradeDatabase(t, ctx)
	repo := NewChannelRepository(db).(*channelRepository)
	channel, err := repo.CreateUpstreamChannel(ctx, service.UpstreamChannelMutation{Code: "cost-fixture", Name: "Fixture channel", Confirm: true})
	require.NoError(t, err)
	var account int64
	require.NoError(t, db.QueryRow(`INSERT INTO accounts(name,platform,type,credentials) VALUES('Fixture account','openai','apikey','{"base_url":"https://cost.example.invalid/v1","api_key":"fixture-secret"}') RETURNING id`).Scan(&account))
	_, err = repo.BindUpstreamChannelAccounts(ctx, service.UpstreamChannelBindingsMutation{ChannelID: channel.ID, Bindings: []service.UpstreamChannelBinding{{AccountID: account}}, Confirm: true})
	require.NoError(t, err)
	options, err := repo.ListChannelCostOptions(ctx)
	require.NoError(t, err)
	require.Len(t, options, 1)
	require.Equal(t, "Fixture channel", options[0].Name)
	var unbound int64
	require.NoError(t, db.QueryRow(`INSERT INTO accounts(name,platform,type,credentials) VALUES('Fixture channel-Second','openai','apikey','{"base_url":"https://cost.example.invalid/v1"}') RETURNING id`).Scan(&unbound))
	options, err = repo.ListChannelCostOptions(ctx)
	require.NoError(t, err)
	require.Len(t, options, 1)
	require.Equal(t, 2, options[0].Accounts)
	var bindings int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM upstream_channel_bindings WHERE account_id=$1 AND channel_id IS NOT NULL`, unbound).Scan(&bindings))
	require.Zero(t, bindings, "recharge classification does not change saved ownership")
	raw, err := json.Marshal(options)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-secret")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	draft := service.ChannelCostDraft{RequestID: uuid.NewString(), ChannelKey: options[0].Key, Amount: "123.4", Currency: "CNY", RechargedAt: at}
	const count = 5
	records := make([]*service.ChannelCostRecord, count)
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Add(1)
		go func() { defer wg.Done(); records[i], errs[i] = repo.CreateChannelCostRecord(ctx, draft, 0) }()
	}
	wg.Wait()
	for i := range count {
		require.NoError(t, errs[i])
		require.Equal(t, records[0].ID, records[i].ID)
	}
	require.Equal(t, "123.40", records[0].Amount)
	changed := draft
	changed.Amount = "124"
	_, err = repo.CreateChannelCostRecord(ctx, changed, 0)
	require.ErrorIs(t, err, service.ErrChannelCostConflict)
	usd := draft
	usd.RequestID = uuid.NewString()
	usd.Currency = "USD"
	usd.Amount = "5.01"
	usd.RechargedAt = at.Add(time.Minute)
	second, err := repo.CreateChannelCostRecord(ctx, usd, 0)
	require.NoError(t, err)
	page, err := repo.ListChannelCostRecords(ctx, 1, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, page.Total)
	require.Equal(t, second.ID, page.Items[0].ID)
	require.Equal(t, "USD", page.Items[0].Currency)
	page, err = repo.ListChannelCostRecords(ctx, 2, 1)
	require.NoError(t, err)
	require.Equal(t, "CNY", page.Items[0].Currency)
	_, err = db.Exec(`UPDATE upstream_channels SET name='Renamed channel' WHERE id=$1`, channel.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE accounts SET deleted_at=NOW() WHERE id IN ($1,$2)`, account, unbound)
	require.NoError(t, err)
	options, err = repo.ListChannelCostOptions(ctx)
	require.NoError(t, err)
	require.Empty(t, options)
	replay, err := repo.CreateChannelCostRecord(ctx, draft, 0)
	require.NoError(t, err)
	require.Equal(t, "Fixture channel", replay.ChannelName)
	require.Equal(t, records[0].ID, replay.ID)
	missing := draft
	missing.RequestID = uuid.NewString()
	_, err = repo.CreateChannelCostRecord(ctx, missing, 0)
	require.ErrorIs(t, err, service.ErrChannelCostValidation)
	var providers, usage int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM mature_providers`).Scan(&providers))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM usage_logs`).Scan(&usage))
	require.Zero(t, providers)
	require.Zero(t, usage)
}
