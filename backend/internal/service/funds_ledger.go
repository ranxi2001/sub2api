package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrFundsLedgerFilter = infraerrors.BadRequest("FUNDS_LEDGER_FILTER", "Invalid time range or pagination")

type FundsLedgerFilter struct {
	From, Until                    time.Time
	IncomePage, CostPage, PageSize int
	Breakdown                      bool
	CostChannelID                  string
}
type RechargeRow struct {
	ChannelID   string  `json:"channel_id"`
	ChannelName string  `json:"channel_name"`
	Income      *string `json:"income"`
	Cost        string  `json:"cost"`
	Profit      string  `json:"profit"`
	Records     int64   `json:"records"`
}
type FundsLedgerSummary struct {
	Income          string  `json:"income"`
	Cost            string  `json:"cost"`
	Profit          string  `json:"profit"`
	Margin          *string `json:"margin"`
	Complete        bool    `json:"complete"`
	UnknownIncome   int64   `json:"unknown_income"`
	BookValueIncome int64   `json:"book_value_income"`
	RefundedOrders  int64   `json:"refunded_orders"`
}
type FundsIncomeRecord struct {
	UserRechargeRecord
	Included bool `json:"included"`
}
type FundsIncomePage struct {
	Items    []FundsIncomeRecord `json:"items"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}
type FundsCostPage struct {
	Items    []ChannelCostRecord `json:"items"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}
type FundsLedgerSnapshot struct {
	Rows                     *[]RechargeRow     `json:"rows,omitempty"`
	From                     time.Time          `json:"from"`
	Until                    time.Time          `json:"until"`
	QueriedAt                time.Time          `json:"queried_at"`
	Currency                 string             `json:"currency"`
	Summary                  FundsLedgerSummary `json:"summary"`
	Income                   FundsIncomePage    `json:"income"`
	Costs                    FundsCostPage      `json:"costs"`
	UnlinkedLegacyCardOrders int64              `json:"unlinked_legacy_card_orders"`
}
type FundsLedgerRepository interface {
	ReadFundsLedger(context.Context, FundsLedgerFilter) (*FundsLedgerSnapshot, error)
}

func NormalizeFundsLedgerFilter(f *FundsLedgerFilter) error {
	// Validate absolute query bounds, not the calendar year in the process timezone.
	f.From, f.Until = f.From.UTC(), f.Until.UTC()
	if f.Breakdown && f.Until.Sub(f.From) > 32*24*time.Hour ||
		f.CostChannelID != "" && (!f.Breakdown || !opsGroupID.MatchString(f.CostChannelID)) {
		return ErrFundsLedgerFilter
	}
	if f.From.IsZero() || f.Until.IsZero() || f.From.Year() < 1970 || !f.From.Before(f.Until) ||
		f.Until.Year() > 9999 || f.IncomePage < 1 || f.IncomePage > 10000 ||
		f.CostPage < 1 || f.CostPage > 10000 || f.PageSize < 1 || f.PageSize > 100 {
		return ErrFundsLedgerFilter
	}
	return nil
}
