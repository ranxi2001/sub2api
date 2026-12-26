package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestSubsiteCommissionBatchOverdraft(t *testing.T) {
	site := int64(3)
	pricing := &service.AgentBillingSnapshot{SubsiteID: &site}
	commands := []*service.UsageBillingCommand{{AgentPricing: pricing, BalanceCost: 10}, {BalanceCost: 7}, {BalanceCost: 1}, {AgentPricing: pricing, BalanceCost: 10}}
	offsets := laterPersonalDebits(commands, []bool{true, false, true, true})
	closing := decimal.NewFromInt(-8)
	for index, want := range map[int]string{0: "5", 3: "0"} {
		_, margin := service.CommissionAmount(decimal.NewFromInt(10), decimal.NewFromInt(5), closing.Add(offsets[index]), decimal.Zero, false)
		require.Equal(t, want, margin.String())
	}
}
