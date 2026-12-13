package service

import (
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

type spendBin struct {
	Bucket  int   `json:"bucket"`
	Members int64 `json:"members"`
	Weight  int64 `json:"weight"`
}

// Merge adjacent sparse bins. Never serialize counts, monetary boundaries or exact weights.
func privateRankChart(bins []spendBin, viewerBin int, tieEnd int64) *usagestats.PrivateRankChart {
	var merged []spendBin
	var acc spendBin
	var total int64
	previous := -1
	for _, b := range bins {
		if b.Bucket <= previous || b.Bucket > 3 || b.Members <= 0 || b.Weight < 0 || b.Weight > 100*b.Members {
			return nil
		}
		previous = b.Bucket
		total += b.Members
		acc.Bucket = b.Bucket
		acc.Members += b.Members
		acc.Weight += b.Weight
		if acc.Members >= 5 {
			merged = append(merged, acc)
			acc = spendBin{}
		}
	}
	if total < 20 || len(merged) < 2 || tieEnd < 1 || tieEnd > total || viewerBin < 0 || viewerBin > previous {
		return nil
	}
	if acc.Members > 0 {
		last := &merged[len(merged)-1]
		last.Bucket = acc.Bucket
		last.Members += acc.Members
		last.Weight += acc.Weight
	}
	chart := &usagestats.PrivateRankChart{TopPercent: int((tieEnd*10+total-1)/total) * 10, OwnBin: -1}
	for i, b := range merged {
		if chart.OwnBin < 0 && viewerBin <= b.Bucket {
			chart.OwnBin = i
		}
		// Height and nominal benefit each have only a few display levels.
		chart.Bars = append(chart.Bars, max(1, int((10*b.Members+total/2)/total)))
		chart.Points = append(chart.Points, int((4*b.Weight+50*b.Members)/(100*b.Members)))
	}
	return chart
}

// ProjectUsageRank omits all monetary fields and peer rows, even for a dry run.
func ProjectUsageRank(preview json.RawMessage, viewerID int64) (*usagestats.PrivateUsageRank, error) {
	if viewerID <= 0 {
		return nil, errors.New("invalid viewer")
	}
	var snapshot struct {
		Distribution []spendBin `json:"distribution"`
		Day          string
		GroupID      int64 `json:"group_id"`
		Rows         []struct {
			Rank   int
			Bucket int   `json:"bucket"`
			TieEnd int64 `json:"tie_end"`
			UserID int64 `json:"user_id"`
		}
	}
	if err := json.Unmarshal(preview, &snapshot); err != nil {
		return nil, err
	}
	for _, row := range snapshot.Rows {
		if row.UserID == viewerID && row.Rank > 0 {
			return &usagestats.PrivateUsageRank{Day: snapshot.Day, GroupID: snapshot.GroupID, Rank: row.Rank, Chart: privateRankChart(snapshot.Distribution, row.Bucket, row.TieEnd)}, nil
		}
	}
	return nil, nil
}
