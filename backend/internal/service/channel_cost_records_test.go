package service

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestChannelCostDraftAmountsAndTime(t *testing.T) {
	at := time.Date(2026, 1, 10, 18, 30, 0, 123456789, time.FixedZone("CST", 8*3600))
	draft := func() ChannelCostDraft {
		return ChannelCostDraft{RequestID: uuid.NewString(), ChannelID: "manual-example1", PaymentMethod: "wechat", Amount: "10.1", Currency: "CNY", RechargedAt: at}
	}
	d := draft()
	require.NoError(t, NormalizeChannelCostDraft(&d))
	require.Equal(t, "10.10", d.Amount)
	require.Equal(t, time.UTC, d.RechargedAt.Location())
	require.True(t, at.Truncate(time.Microsecond).Equal(d.RechargedAt))
	for _, amount := range []string{"0", "0.00", "-1", "NaN", "Infinity", "1e2", "1.001", "1000000000000", "01", " 1"} {
		t.Run(amount, func(t *testing.T) {
			d := draft()
			d.Amount = amount
			require.ErrorIs(t, NormalizeChannelCostDraft(&d), ErrChannelCostValidation)
		})
	}
	for _, amount := range []string{"0.01", "1", "999999999999.99"} {
		d := draft()
		d.Amount = amount
		d.Currency = "USD"
		require.NoError(t, NormalizeChannelCostDraft(&d))
	}
	for _, mutate := range []func(*ChannelCostDraft){
		func(d *ChannelCostDraft) { d.Currency = "EUR" },
		func(d *ChannelCostDraft) { d.PaymentMethod = "cash" },
		func(d *ChannelCostDraft) { d.RequestID = "invalid" },
		func(d *ChannelCostDraft) { d.ChannelID = "" },
		func(d *ChannelCostDraft) { d.RechargedAt = time.Time{} },
		func(d *ChannelCostDraft) { d.RechargedAt = time.Now().Add(time.Hour) },
	} {
		d := draft()
		mutate(&d)
		require.ErrorIs(t, NormalizeChannelCostDraft(&d), ErrChannelCostValidation)
	}
}
