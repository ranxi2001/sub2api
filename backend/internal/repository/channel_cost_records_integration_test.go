//go:build integration

package repository

import (
	"context"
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
	rechargeURL := "https://supplier.example/recharge"
	channel, err := repo.CreateUpstreamChannel(ctx, service.UpstreamChannelMutation{Code: "supplier-a", Name: "Supplier A", Confirm: true, RechargeURL: &rechargeURL})
	require.NoError(t, err)
	require.Equal(t, rechargeURL, channel.RechargeURL)
	other, err := repo.CreateUpstreamChannel(ctx, service.UpstreamChannelMutation{Code: "supplier-b", Name: "Supplier B", Confirm: true})
	require.NoError(t, err)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	draft := service.ChannelCostDraft{RequestID: uuid.NewString(), ChannelID: channel.ID, Amount: "123.4", Currency: "CNY", PaymentMethod: "wechat", RechargedAt: at}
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
			d.ChannelID = other.ID
		}
		_, err = repo.CreateChannelCostRecord(ctx, d, 0)
		require.NoError(t, err)
	}
	list := func(channelID int64, method string, page, size int) *service.ChannelCostPage {
		t.Helper()
		out, e := repo.ListChannelCostRecords(ctx, service.ChannelCostFilter{ChannelID: channelID, PaymentMethod: method, Page: page, PageSize: size})
		require.NoError(t, e)
		return out
	}
	all := list(0, "", 1, 2)
	require.EqualValues(t, 4, all.Total)
	require.Len(t, all.Items, 2)
	require.Equal(t, "okx", all.Items[0].PaymentMethod)
	require.Equal(t, "wechat", list(0, "", 2, 2).Items[1].PaymentMethod)
	filtered := list(channel.ID, "binance", 1, 20)
	require.EqualValues(t, 1, filtered.Total)
	require.Equal(t, "USD", filtered.Items[0].Currency)
	require.Zero(t, list(other.ID, "wechat", 1, 20).Total)
	require.Len(t, list(other.ID, "wechat", 1, 20).Channels, 2)
	renamed, err := repo.UpdateUpstreamChannel(ctx, channel.ID, service.UpstreamChannelMutation{Name: "Renamed", Revision: &channel.Revision, Confirm: true})
	require.NoError(t, err)
	require.Equal(t, rechargeURL, renamed.RechargeURL, "omitted URL preserves configuration")
	require.NoError(t, repo.DeleteUpstreamChannel(ctx, channel.ID, service.UpstreamChannelMutation{Revision: &renamed.Revision, Confirm: true}))
	replay, err := repo.CreateChannelCostRecord(ctx, draft, 0)
	require.NoError(t, err)
	require.Equal(t, "Supplier A", replay.ChannelName)
	require.Len(t, list(channel.ID, "", 1, 20).Items, 3)
	require.Len(t, list(0, "", 1, 20).Channels, 2, "removed channels remain filterable")
	draft.RequestID = uuid.NewString()
	_, err = repo.CreateChannelCostRecord(ctx, draft, 0)
	require.ErrorIs(t, err, service.ErrUpstreamChannelNotFound)
	var usage int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM usage_logs").Scan(&usage))
	require.Zero(t, usage)
}
