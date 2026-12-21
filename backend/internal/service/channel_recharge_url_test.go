package service

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestChannelRechargeURL(t *testing.T) {
	for _, value := range []string{"", "https://supplier.example/console/topup", "http://supplier.example/recharge"} {
		got, err := NormalizeChannelRechargeURL(value)
		require.NoError(t, err)
		require.Equal(t, value, got)
	}
	for _, value := range []string{"javascript:alert(1)", "//supplier.example", "https://user:password@supplier.example", "https://supplier.example?token=secret", "https://supplier.example/#secret"} {
		_, err := NormalizeChannelRechargeURL(value)
		require.ErrorIs(t, err, ErrUpstreamChannelValidation)
	}
}

func TestChannelCostFilterMethods(t *testing.T) {
	for _, method := range []string{"", "wechat", "alipay", "binance", "okx"} {
		require.NoError(t, ValidateChannelCostFilter(ChannelCostFilter{ChannelID: "manual-example1", PaymentMethod: method, Page: 1, PageSize: 20}))
	}
	for _, filter := range []ChannelCostFilter{
		{PaymentMethod: "cash", Page: 1, PageSize: 20},
		{ChannelID: "invalid", Page: 1, PageSize: 20},
		{Page: 0, PageSize: 20},
		{Page: 1, PageSize: 101},
	} {
		require.ErrorIs(t, ValidateChannelCostFilter(filter), ErrChannelCostValidation)
	}
}
