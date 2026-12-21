package service

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestUserRechargeFilterValidation(t *testing.T) {
	valid := UserRechargeFilter{From: time.Unix(0, 0), Until: time.Now(), Page: 1, PageSize: 20}
	for _, method := range []string{"", "binance_pay", "okx_pay", "bepusdt", "easypay", "alipay", "wxpay", "stripe", "airwallex", "unknown"} {
		f := valid
		f.Method = method
		require.NoError(t, ValidateUserRechargeFilter(&f))
	}
	for _, mutate := range []func(*UserRechargeFilter){
		func(f *UserRechargeFilter) { f.Method = "unsupported" },
		func(f *UserRechargeFilter) { f.Source = "unsupported" },
		func(f *UserRechargeFilter) { f.Page = 0 },
		func(f *UserRechargeFilter) { f.PageSize = 1000 },
		func(f *UserRechargeFilter) { f.From = f.Until },
		func(f *UserRechargeFilter) { f.Until = time.Now().Add(time.Hour) },
	} {
		f := valid
		mutate(&f)
		require.ErrorIs(t, ValidateUserRechargeFilter(&f), ErrUserRechargeFilter)
	}
}
