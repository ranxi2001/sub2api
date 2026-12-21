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

func TestChannelCostLedgerFiltersRetriesAndHistory(t *testing.T) {
	ctx := context.Background()
	db, _ := newImageUpgradeDatabase(t, ctx)
	repo := NewChannelRepository(db).(*channelRepository)
	var providerA, providerB int64
	require.NoError(t, db.QueryRow("INSERT INTO mature_providers(name,site_type,base_url) VALUES('Provider A','sub2api','https://supplier-a.example') RETURNING id").Scan(&providerA))
	require.NoError(t, db.QueryRow("INSERT INTO mature_providers(name,site_type,base_url) VALUES('Provider B','sub2api','https://supplier-b.example') RETURNING id").Scan(&providerB))
	channel, other := "manual-supplierA", "manual-supplierB"
	config := service.AccountOpsConfig{Groups: []service.AccountOpsGroup{
		{ID: channel, Name: "Display A", ProviderID: providerA},
		{ID: other, Name: "Display B", ProviderID: providerB},
	}}
	saveConfig := func() {
		t.Helper()
		raw, e := json.Marshal(config)
		require.NoError(t, e)
		_, e = db.Exec("INSERT INTO settings(key,value) VALUES('account_ops_notifications_v1',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value", string(raw))
		require.NoError(t, e)
	}
	saveConfig()
	targets, err := repo.ListChannelRechargeTargets(ctx)
	require.NoError(t, err)
	require.Len(t, targets, 2)
	require.Equal(t, "Display A", targets[0].Name)
	require.Equal(t, "https://supplier-a.example", targets[0].PlatformURL)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	draft := service.ChannelCostDraft{RequestID: uuid.NewString(), ChannelID: channel, Amount: "123.4", Currency: "CNY", PaymentMethod: "wechat", RechargedAt: at}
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
	changed.PaymentMethod = "alipay"
	_, err = repo.CreateChannelCostRecord(ctx, changed, 0)
	require.ErrorIs(t, err, service.ErrChannelCostConflict)
	for i, method := range []string{"alipay", "binance", "okx"} {
		d := draft
		d.RequestID, d.PaymentMethod = uuid.NewString(), method
		d.Currency = "USD"
		d.RechargedAt = at.Add(time.Duration(i+1) * time.Minute)
		if method == "okx" {
			d.ChannelID = other
		}
		_, err = repo.CreateChannelCostRecord(ctx, d, 0)
		require.NoError(t, err)
	}
	list := func(channelID string, method string, page, size int) *service.ChannelCostPage {
		t.Helper()
		out, e := repo.ListChannelCostRecords(ctx, service.ChannelCostFilter{ChannelID: channelID, PaymentMethod: method, Page: page, PageSize: size})
		require.NoError(t, e)
		return out
	}
	all := list("", "", 1, 2)
	require.EqualValues(t, 4, all.Total)
	require.Len(t, all.Items, 2)
	require.Equal(t, "okx", all.Items[0].PaymentMethod)
	require.Equal(t, "wechat", list("", "", 2, 2).Items[1].PaymentMethod)
	filtered := list(channel, "binance", 1, 20)
	require.EqualValues(t, 1, filtered.Total)
	require.Equal(t, "USD", filtered.Items[0].Currency)
	require.Zero(t, list(other, "wechat", 1, 20).Total)
	require.Len(t, list(other, "wechat", 1, 20).Channels, 2)
	// Renaming/removing the displayed group must not erase historical costs.
	config.Groups[0].Name = "Renamed"
	saveConfig()
	config.Groups = config.Groups[1:]
	saveConfig()
	replay, err := repo.CreateChannelCostRecord(ctx, draft, 0)
	require.NoError(t, err)
	require.Equal(t, "Display A", replay.ChannelName)
	require.Len(t, list(channel, "", 1, 20).Items, 3)
	require.Len(t, list("", "", 1, 20).Channels, 2, "removed channels remain filterable")
	draft.RequestID = uuid.NewString()
	_, err = repo.CreateChannelCostRecord(ctx, draft, 0)
	require.ErrorIs(t, err, service.ErrUpstreamChannelNotFound)
	var usage int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM usage_logs").Scan(&usage))
	require.Zero(t, usage)
}
