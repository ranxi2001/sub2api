//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type discountReaderStub struct{ UsageLogRepository }

func (discountReaderStub) UsageDiscountRate(context.Context, int64, int64, time.Time, float64) (float64, error) {
	return .1632, nil
}

func TestUsageDiscountOrdinaryTokenOnly(t *testing.T) {
	id := int64(1)
	key := &APIKey{GroupID: &id, Group: &Group{ID: id, RateMultiplier: .17}}
	for _, tc := range []struct {
		name           string
		current, floor float64
		custom         bool
		want           float64
	}{
		{"ordinary", .17, .12, false, .1632}, {"lower manual", .15, .12, false, .15}, {"expensive account", .17, .30, false, .17}, {"price card", .17, .12, true, .17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{Extra: map[string]any{AccountCostMultiplierExtraKey: tc.floor}}
			cost := &CostBreakdown{TotalCost: 2, ActualCost: 2 * tc.current, BillingMode: string(BillingModeToken)}
			rate, original := applyUsageDiscount(context.Background(), discountReaderStub{}, nil, key, &User{ID: 1}, account, time.Now(), cost, tc.current, func() bool { return tc.custom })
			require.Equal(t, tc.want, rate)
			if tc.want < tc.current {
				require.NotNil(t, original)
				require.Equal(t, tc.current, *original)
			} else {
				require.Nil(t, original)
			}
			require.Equal(t, 2*tc.want, cost.ActualCost)
			require.Equal(t, 2., cost.TotalCost)
		})
	}
}
