package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestBalanceSettlementScope(t *testing.T) {
	amount := 1.0
	id := int64(7)
	mode := string(service.BillingModeToken)
	base := service.UsageBillingCommand{BalanceCost: amount, QuotedActualCost: &amount}
	usage := service.UsageLog{BillingMode: &mode}
	require.True(t, canQueueBalance(&base, &usage))
	require.False(t, canQueueBalance(&base, nil))
	for name, mutate := range map[string]func(*service.UsageBillingCommand){
		"team":             func(c *service.UsageBillingCommand) { c.TeamID = &id },
		"funding fence":    func(c *service.UsageBillingCommand) { c.FundingLeaseID = "lease" },
		"agent or subsite": func(c *service.UsageBillingCommand) { c.AgentPricing = &service.AgentBillingSnapshot{SubsiteID: &id} },
		"subscription":     func(c *service.UsageBillingCommand) { c.SubscriptionID = &id },
		"unquoted":         func(c *service.UsageBillingCommand) { c.QuotedActualCost = nil },
		"free":             func(c *service.UsageBillingCommand) { c.BalanceCost = 0 },
		"image":            func(c *service.UsageBillingCommand) { c.ImageCount = 1 },
	} {
		c := base
		mutate(&c)
		require.False(t, canQueueBalance(&c, &usage), name)
	}
	usage.VideoCount = 1
	require.False(t, canQueueBalance(&base, &usage))
}
