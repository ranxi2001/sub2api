package service

import (
	"encoding/json"
	"errors"

	"github.com/shopspring/decimal"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

// The same projection can be used for a published snapshot. A user endpoint
// must derive viewerID from its authenticated subject, never from the query.
func ProjectUsageRank(preview json.RawMessage, viewerID int64) (usagestats.PrivateUsageRank, error) {
	var snapshot struct {
		GroupID int64 `json:"group_id"`
		Day     string
		Rows    []struct {
			Rank   int
			UserID int64 `json:"user_id"`
			Spent  decimal.Decimal
		}
	}
	if err := json.Unmarshal(preview, &snapshot); err != nil {
		return usagestats.PrivateUsageRank{}, err
	}
	if viewerID <= 0 {
		return usagestats.PrivateUsageRank{}, errors.New("invalid viewer")
	}
	result := usagestats.PrivateUsageRank{GroupID: snapshot.GroupID, Day: snapshot.Day, Rows: []usagestats.PrivateUsageRankRow{}}
	var n decimal.Decimal
	for _, row := range snapshot.Rows {
		if row.UserID == viewerID && row.Spent.IsPositive() {
			n = row.Spent
			result.OwnSpend = n.String()
			break
		}
	}
	// No comparison without a personal baseline; don't expose small cohorts.
	for _, row := range snapshot.Rows {
		self := row.UserID == viewerID
		if !self && (result.OwnSpend == "" || len(snapshot.Rows) < 5) {
			continue
		}
		out := usagestats.PrivateUsageRankRow{Rank: row.Rank, Self: self}
		if !self {
			switch {
			case row.Spent.Mul(decimal.NewFromInt(2)).LessThan(n):
				out.Band = "lt_half"
			case row.Spent.LessThan(n):
				out.Band = "half_to_one"
			case row.Spent.LessThan(n.Mul(decimal.NewFromInt(2))):
				out.Band = "one_to_two"
			case row.Spent.LessThan(n.Mul(decimal.NewFromInt(5))):
				out.Band = "two_to_five"
			default:
				out.Band = "five_plus"
			}
		}
		result.Rows = append(result.Rows, out)
	}
	return result, nil
}
