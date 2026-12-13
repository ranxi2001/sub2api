package service

import (
	"encoding/json"
	"errors"

	"github.com/shopspring/decimal"
)

// The same projection can be used for a published snapshot. A user endpoint
// must derive viewerID from its authenticated subject, never from the query.
type PrivateUsageRank struct {
	Day      string                `json:"day"`
	OwnSpend *decimal.Decimal      `json:"own_spend,omitempty"`
	Rows     []PrivateUsageRankRow `json:"rows"`
}
type PrivateUsageRankRow struct {
	Rank int    `json:"rank"`
	Self bool   `json:"self"`
	Band string `json:"band,omitempty"`
}

func ProjectUsageRank(preview json.RawMessage, viewerID int64) (PrivateUsageRank, error) {
	var snapshot struct {
		Day  string
		Rows []struct {
			Rank   int
			UserID int64 `json:"user_id"`
			Spent  decimal.Decimal
		}
	}
	if err := json.Unmarshal(preview, &snapshot); err != nil {
		return PrivateUsageRank{}, err
	}
	if viewerID <= 0 {
		return PrivateUsageRank{}, errors.New("invalid viewer")
	}
	result := PrivateUsageRank{Day: snapshot.Day, Rows: []PrivateUsageRankRow{}}
	for _, row := range snapshot.Rows {
		if row.UserID == viewerID && row.Spent.IsPositive() {
			v := row.Spent
			result.OwnSpend = &v
			break
		}
	}
	// No comparison without a personal baseline; don't expose small cohorts.
	for _, row := range snapshot.Rows {
		self := row.UserID == viewerID
		if !self && (result.OwnSpend == nil || len(snapshot.Rows) < 5) {
			continue
		}
		out := PrivateUsageRankRow{Rank: row.Rank, Self: self}
		if !self {
			n := *result.OwnSpend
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
