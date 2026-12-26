package service

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

const (
	SettingCommissionDays    = "commission_freeze_days"
	SettingCommissionPercent = "commission_platform_percent"
)

type CommissionFilter struct {
	Site       int64
	Source     string
	Start, End *time.Time
	Page       int
	Frozen     bool
}

type CommissionEntry struct {
	ID         int64            `json:"id"`
	Site       int64            `json:"subsite_id"`
	Source     string           `json:"source"`
	Amount     decimal.Decimal  `json:"amount"`
	Created    time.Time        `json:"created_at"`
	Unlock     *time.Time       `json:"unlock_at"`
	Frozen     bool             `json:"frozen"`
	Request    string           `json:"request_id"`
	Operation  string           `json:"operation_id"`
	Actor      *int64           `json:"actor_id"`
	Reason     string           `json:"reason"`
	Mode       string           `json:"rebate_mode"`
	Percent    *decimal.Decimal `json:"platform_percent"`
	Original   *int64           `json:"original_id"`
	Settlement *int64           `json:"settlement_id"`
}

type CommissionWallet struct {
	Frozen    decimal.Decimal   `json:"frozen"`
	Available decimal.Decimal   `json:"available"`
	Lifetime  decimal.Decimal   `json:"lifetime"`
	Debt      decimal.Decimal   `json:"debt"`
	Entries   []CommissionEntry `json:"entries"`
	More      bool              `json:"more"`
}

type CommissionAction struct {
	Source    string `json:"source"`
	Amount    string `json:"amount"`
	Reason    string `json:"reason"`
	Operation string `json:"operation_id"`
}

type CommissionStore interface {
	Wallet(context.Context, CommissionFilter) (*CommissionWallet, error)
	CommissionAction(context.Context, int64, int64, CommissionAction) (string, error)
	ConfigureUpstream(context.Context, int64, string, int64) error
	CreateUpstreamGroup(context.Context, int64, int64, int64, string) error
}

func (sites *SubsiteService) ApplyCommission(ctx context.Context, site, actor int64, action CommissionAction) (string, error) {
	store, ok := sites.repo.(CommissionStore)
	if !ok {
		return "", ErrServiceUnavailable
	}
	code, err := store.CommissionAction(ctx, site, actor, action)
	if err == nil && action.Source == "transfer_balance" && sites.afterTransfer != nil {
		sites.afterTransfer(ctx, actor)
	}
	return code, err
}

func CommissionAmount(billed, purchase, netBalance, percent decimal.Decimal, self bool) (decimal.Decimal, decimal.Decimal) {
	paid := decimal.Max(decimal.Zero, billed.Add(decimal.Min(decimal.Zero, netBalance)))
	if self {
		return paid, paid.Mul(decimal.NewFromInt(100).Sub(percent)).Shift(-2).Truncate(8)
	}
	return paid, decimal.Max(decimal.Zero, paid.Sub(purchase)).Truncate(8)
}
