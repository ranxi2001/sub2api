package service

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestRechargeSummaryWindowAndChannel(t *testing.T) {
	start := time.Unix(0, 0)
	filter := FundsLedgerFilter{From: start, Until: start.Add(32 * 24 * time.Hour), IncomePage: 1, CostPage: 1, PageSize: 20, Breakdown: true, CostChannelID: "manual-fixture1"}
	require.NoError(t, NormalizeFundsLedgerFilter(&filter))
	filter.Until = filter.Until.Add(time.Second)
	require.ErrorIs(t, NormalizeFundsLedgerFilter(&filter), ErrFundsLedgerFilter)
	filter.Until = start.Add(time.Hour)
	filter.CostChannelID = "bad id"
	require.ErrorIs(t, NormalizeFundsLedgerFilter(&filter), ErrFundsLedgerFilter)
}

func TestFundsLedgerRequiresOrderedDatesAndBoundedPages(t *testing.T) {
	f := FundsLedgerFilter{From: time.Unix(0, 0), Until: time.Now(), IncomePage: 1, CostPage: 1, PageSize: 20}
	require.NoError(t, NormalizeFundsLedgerFilter(&f))
	for _, change := range []func(*FundsLedgerFilter){
		func(f *FundsLedgerFilter) { f.From = f.Until },
		func(f *FundsLedgerFilter) { f.From = time.Time{} },
		func(f *FundsLedgerFilter) { f.IncomePage = 0 },
		func(f *FundsLedgerFilter) { f.CostPage = 10001 },
		func(f *FundsLedgerFilter) { f.PageSize = 101 },
	} {
		bad := f
		change(&bad)
		require.ErrorIs(t, NormalizeFundsLedgerFilter(&bad), ErrFundsLedgerFilter)
	}
}

func TestFundsLedgerFilterUnixEpochWithNegativeOffset(t *testing.T) {
	epoch := time.Unix(0, 0).In(time.FixedZone("UTC-5", -5*3600))
	require.Equal(t, 1969, epoch.Year())
	f := FundsLedgerFilter{From: epoch, Until: time.Now(), IncomePage: 1, CostPage: 1, PageSize: 20}
	require.NoError(t, NormalizeFundsLedgerFilter(&f))
	require.Equal(t, time.UTC, f.From.Location())
	require.True(t, f.From.Equal(time.Unix(0, 0)))
	f.From = epoch.Add(-time.Nanosecond)
	require.Error(t, NormalizeFundsLedgerFilter(&f))
}
