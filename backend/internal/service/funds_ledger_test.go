package service

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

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
