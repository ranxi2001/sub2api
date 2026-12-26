package service

import (
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestSubsiteCommissionCollectedOnly(t *testing.T) {
	for _, test := range []struct {
		name, net, paid, amount string
		self                    bool
	}{
		{"spread", "1", "10", "4", false},
		{"partial overdraft", "-2.5", "7.5", "1.5", false},
		{"no margin", "-7", "3", "0", false},
		{"no receipt", "-20", "0", "0", true},
		{"self four percent", "0", "10", "9.6", true},
		{"self partial", "-7.00000001", "2.99999999", "2.87999999", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			paid, amount := CommissionAmount(decimal.NewFromInt(10), decimal.NewFromInt(6), decimal.RequireFromString(test.net), decimal.NewFromInt(4), test.self)
			require.Equal(t, test.paid, paid.String())
			require.Equal(t, test.amount, amount.String())
		})
	}
}
