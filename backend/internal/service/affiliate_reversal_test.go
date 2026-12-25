//go:build unit

package service

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlanRefundReversal(t *testing.T) {
	// 最近一笔充值 100（返利 3），更早一笔充值 200（当时比例 5%，返利 10）。
	recent := AffiliateReversibleAccrual{LedgerID: 2, Amount: 3, Remaining: 3, BaseAmount: 100}
	older := AffiliateReversibleAccrual{LedgerID: 1, Amount: 10, Remaining: 10, BaseAmount: 200}
	legacy := AffiliateReversibleAccrual{LedgerID: 3, Amount: 3, Remaining: 3}

	tests := []struct {
		name     string
		accruals []AffiliateReversibleAccrual
		refund   float64
		rate     float64
		want     []AffiliateReversal
	}{
		{name: "partial refund of the latest recharge", accruals: []AffiliateReversibleAccrual{recent, older}, refund: 50, rate: 3,
			want: []AffiliateReversal{{LedgerID: 2, Amount: 1.5, BaseAmount: 50}}},
		{name: "spills into the older recharge at its own rate", accruals: []AffiliateReversibleAccrual{recent, older}, refund: 140, rate: 3,
			want: []AffiliateReversal{{LedgerID: 2, Amount: 3, BaseAmount: 100}, {LedgerID: 1, Amount: 2, BaseAmount: 40}}},
		{name: "never exceeds accrued rebates", accruals: []AffiliateReversibleAccrual{recent, older}, refund: 5000, rate: 3,
			want: []AffiliateReversal{{LedgerID: 2, Amount: 3, BaseAmount: 100}, {LedgerID: 1, Amount: 10, BaseAmount: 200}}},
		{name: "only the unreversed part is left", accruals: []AffiliateReversibleAccrual{{LedgerID: 2, Amount: 3, Remaining: 1.5, BaseAmount: 100}}, refund: 80, rate: 3,
			want: []AffiliateReversal{{LedgerID: 2, Amount: 1.5, BaseAmount: 50}}},
		{name: "rebate truncated by the per-invitee cap", accruals: []AffiliateReversibleAccrual{{LedgerID: 4, Amount: 1, Remaining: 1, BaseAmount: 100}}, refund: 50, rate: 3,
			want: []AffiliateReversal{{LedgerID: 4, Amount: 0.5, BaseAmount: 50}}},
		{name: "legacy accrual uses the current rate", accruals: []AffiliateReversibleAccrual{legacy}, refund: 50, rate: 3,
			want: []AffiliateReversal{{LedgerID: 3, Amount: 1.5, BaseAmount: 50}}},
		{name: "legacy accrual without a rate is skipped", accruals: []AffiliateReversibleAccrual{legacy, older}, refund: 20, rate: 0,
			want: []AffiliateReversal{{LedgerID: 1, Amount: 1, BaseAmount: 20}}},
		{name: "no accruals", refund: 50, rate: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, planRefundReversal(tt.accruals, tt.refund, tt.rate))
		})
	}
}

func TestPlanOrderReversal(t *testing.T) {
	accrual := AffiliateReversibleAccrual{LedgerID: 1, Amount: 3, Remaining: 3, BaseAmount: 100}
	require.Equal(t, []AffiliateReversal{{LedgerID: 1, Amount: 0.75, BaseAmount: 25}}, planOrderReversal([]AffiliateReversibleAccrual{accrual}, 0.25))
	require.Equal(t, []AffiliateReversal{{LedgerID: 1, Amount: 3, BaseAmount: 100}}, planOrderReversal([]AffiliateReversibleAccrual{accrual}, 1.0001))

	// 已被手动退款扣过一部分时，只扣剩余的。
	accrual.Remaining = 1
	require.Equal(t, []AffiliateReversal{{LedgerID: 1, Amount: 1, BaseAmount: 100}}, planOrderReversal([]AffiliateReversibleAccrual{accrual}, 1))
}

func TestReverseInviteRebateIgnoresInvalidInput(t *testing.T) {
	// 替身的 ReverseAccruals 会 panic，用来证明这些输入不会走到仓储层。
	svc := &AffiliateService{repo: &paymentFulfillmentAffiliateRepoStub{}}
	for _, amount := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		reversed, err := svc.ReverseInviteRebate(context.Background(), 7, amount)
		require.NoError(t, err)
		require.Zero(t, reversed)
		reversed, err = svc.ReverseInviteRebateForOrder(context.Background(), 7, 1, amount)
		require.NoError(t, err)
		require.Zero(t, reversed)
	}
	var missing *AffiliateService
	_, err := missing.ReverseInviteRebate(context.Background(), 7, 1)
	require.NoError(t, err)
}
