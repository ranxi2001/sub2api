package service

import (
	"context"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrUserRechargeFilter = infraerrors.BadRequest("USER_RECHARGE_FILTER", "Invalid recharge history filter")

type UserRechargeFilter struct {
	From, Until            time.Time
	Search, Source, Method string
	Page, PageSize         int
}
type UserRechargeRecord struct {
	ID             string    `json:"id"`
	UserID         int64     `json:"user_id"`
	UserAccount    string    `json:"user_account"`
	UserName       string    `json:"user_name"`
	Source         string    `json:"source"`
	Kind           string    `json:"kind"`
	Amount         *string   `json:"amount"`
	Currency       *string   `json:"currency"`
	AmountBasis    string    `json:"amount_basis"`
	CreditedAmount *string   `json:"credited_amount"`
	Method         string    `json:"method"`
	MethodDetail   string    `json:"method_detail"`
	Status         string    `json:"status"`
	RefundCurrency *string   `json:"refund_currency"`
	RefundAmount   *string   `json:"refund_amount"`
	RechargedAt    time.Time `json:"recharged_at"`
}
type UserRechargePage struct {
	Items                    []UserRechargeRecord `json:"items"`
	Total                    int64                `json:"total"`
	Page                     int                  `json:"page"`
	PageSize                 int                  `json:"page_size"`
	QueriedAt                time.Time            `json:"queried_at"`
	UnlinkedLegacyCardOrders int64                `json:"unlinked_legacy_card_orders"`
}
type UserRechargeRepository interface {
	ListUserRecharges(context.Context, UserRechargeFilter) (*UserRechargePage, error)
}

func ValidateUserRechargeFilter(f *UserRechargeFilter) error {
	// Validate absolute query bounds, not the calendar year in the process timezone.
	f.From, f.Until = f.From.UTC(), f.Until.UTC()
	f.Search = strings.TrimSpace(f.Search)
	if f.From.IsZero() || f.Until.IsZero() || !f.From.Before(f.Until) ||
		f.From.Year() < 1970 || f.Until.After(time.Now().Add(time.Minute)) ||
		len(f.Search) > 200 || f.Page < 1 || f.Page > 10000 || f.PageSize < 1 || f.PageSize > 100 {
		return ErrUserRechargeFilter
	}
	switch f.Source {
	case "", "payment", "card_auto", "redeem", "admin":
	default:
		return ErrUserRechargeFilter
	}
	switch f.Method {
	case "", "binance_pay", "okx_pay", "bepusdt", "easypay", "alipay", "wxpay", "stripe", "airwallex", "unknown":
	default:
		return ErrUserRechargeFilter
	}
	return nil
}
