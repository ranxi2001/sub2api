//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProfitReconciliationSharedWalletAndFailover(t *testing.T) {
	in := ReconciliationInput{Usage: []ReconciliationUsage{
		{Group: 4, Account: 1, Channel: 7, Revenue: 40, Standard: 30, Cost: 60, Declared: reconNumber(2), Requests: 2},
		{Group: 4, Account: 2, Channel: 7, Revenue: 15, Standard: 20, Cost: 40, Declared: reconNumber(2), Requests: 1},
	}}
	for _, tc := range []struct {
		actual *float64
		status string
		extra  bool
	}{
		{nil, "unavailable", false}, {reconNumber(101), "ok", false}, {reconNumber(102), "ok", false}, {reconNumber(103), "mismatch", true}, {reconNumber(97), "mismatch", false},
	} {
		in.Wallets = []ReconciliationWallet{{Channel: 7, Amount: tc.actual, HistoryDays: 3, Average: 10}}
		rows := reconcileProfit(in, nil)
		require.Len(t, rows, 4)
		g, w := rows[0], rows[3]
		require.Equal(t, "negative", g.Status)
		require.Equal(t, 55., g.Revenue)
		require.Equal(t, 100., g.Cost)
		require.Equal(t, -45., g.Profit)
		require.EqualValues(t, 3, g.Requests)
		require.Equal(t, "wallet", w.Dimension)
		require.Equal(t, tc.status, w.Status)
		require.Equal(t, tc.extra, w.Unrecorded)
		if tc.actual == nil {
			require.Nil(t, w.Deviation)
			require.Nil(t, w.Burn)
			require.Equal(t, "upstream_unavailable", w.Reason)
		} else {
			require.True(t, *w.Burn)
			require.Equal(t, "aggregate_only", w.PriceCheck)
		}
	}
}

func TestProfitReconciliationPrices(t *testing.T) {
	u := ReconciliationUsage{Account: 1, Model: "demo", Standard: 10, Declared: reconNumber(2.8), Tokens: [3]int64{100, 100, 1000}}
	for _, tc := range []struct {
		amount float64
		status string
	}{{28, "ok"}, {28.28, "ok"}, {28.5, "price_suspect"}} {
		u.Reported = &tc.amount
		rows := reconcileProfit(ReconciliationInput{Usage: []ReconciliationUsage{u}}, nil)
		require.Nil(t, rows[0].Margin)
		require.True(t, rows[2].Unlinked)
		p := rows[1]
		require.Equal(t, tc.status, p.Status)
		require.Equal(t, "aggregate_only", p.PriceCheck)
		require.InDelta(t, tc.amount/10, *p.Effective, 1e-9)
		for _, seg := range p.Segments {
			require.Nil(t, seg.Actual)
			require.Nil(t, seg.TokenRatio)
		}
	}
	output := int64(1067)
	e := ReconciliationEvidence{Tokens: [3]*int64{nil, nil, &output}}
	p := reconcileProfit(ReconciliationInput{Usage: []ReconciliationUsage{u}, Evidence: map[string]ReconciliationEvidence{"1:demo": e}}, nil)[1]
	require.Equal(t, "mismatch", p.Status)
	require.Equal(t, 1.067, *p.Segments[2].TokenRatio)
}

func TestProfitReconciliationSegmentEvidence(t *testing.T) {
	n := int64(100)
	r := ReconciliationRow{Declared: reconNumber(2), incomplete: true, Segments: make([]ReconciliationSegment, 3)}
	for i := range r.Segments {
		r.Segments[i].Tokens = n
	}
	r.checkPrice(&ModelPricing{InputPricePerToken: 1, CacheReadPricePerToken: .5, OutputPricePerToken: 3}, ReconciliationEvidence{Tokens: [3]*int64{&n, &n, &n}, Charges: [3]*float64{reconNumber(200), reconNumber(102), reconNumber(600)}})
	require.Equal(t, "price_suspect", r.Status)
	require.Equal(t, 1., *r.Segments[1].Expected)
	require.Equal(t, 1.02, *r.Segments[1].Actual)
	require.Equal(t, 0., *r.Segments[2].Deviation)
}

type reconciliationStub struct {
	ChannelRepository
	ReconciliationStore
	enabled bool
	runs    int
	day     time.Time
}

func (r *reconciliationStub) ReconciliationEnabled(context.Context) (bool, error) {
	return r.enabled, nil
}
func (r *reconciliationStub) ReplaceReconciliation(_ context.Context, d time.Time, _ bool, _ func(ReconciliationInput) []ReconciliationRow) error {
	r.runs++
	r.day = d
	return nil
}
func TestProfitReconciliationSchedule(t *testing.T) {
	repo := &reconciliationStub{}
	s := &ChannelService{repo: repo}
	at := time.Date(2024, 1, 1, 4, 30, 0, 0, ProfitConsumptionLocation())
	require.NoError(t, s.ScheduleReconciliation(context.Background(), at, nil))
	require.Zero(t, repo.runs)
	repo.enabled = true
	require.NoError(t, s.ScheduleReconciliation(context.Background(), at.Add(-time.Second), nil))
	require.Zero(t, repo.runs)
	require.NoError(t, s.ScheduleReconciliation(context.Background(), at.UTC(), nil))
	require.Equal(t, 1, repo.runs)
	require.Equal(t, "2023-12-31", repo.day.Format(time.DateOnly))
}

func TestProfitReconciliationSparseHistoryAndMissingUsage(t *testing.T) {
	for _, tc := range []struct {
		days   int
		amount float64
		burn   bool
	}{
		{2, 80, false}, {3, 30, false}, {7, 31, true},
	} {
		rows := reconcileProfit(ReconciliationInput{Wallets: []ReconciliationWallet{{Channel: 9, Amount: &tc.amount, HistoryDays: tc.days, Average: 10}}}, nil)
		require.Len(t, rows, 1)
		require.True(t, rows[0].Unrecorded)
		require.Nil(t, rows[0].Effective)
		if tc.days < 3 {
			require.Nil(t, rows[0].Burn)
		} else {
			require.Equal(t, tc.burn, *rows[0].Burn)
		}
	}
}

func TestProfitReconciliationMixedRatesAndPartialCoverage(t *testing.T) {
	in := ReconciliationInput{Wallets: []ReconciliationWallet{{Channel: 8, Amount: reconNumber(70)}}, Usage: []ReconciliationUsage{
		{Account: 1, Channel: 8, Standard: 5, Declared: reconNumber(1), Reported: reconNumber(5)},
		{Account: 1, Channel: 8, Standard: 5, Declared: reconNumber(1)},
		{Account: 2, Channel: 8, Standard: 20, Declared: reconNumber(3)},
	}}
	rows := reconcileProfit(in, nil)
	require.Nil(t, rows[1].Actual)
	require.Equal(t, "unavailable", rows[1].PriceCheck)
	require.InDelta(t, 70./30, *rows[3].Declared, 1e-9)
	require.Equal(t, "ok", rows[3].PriceStatus)
}
