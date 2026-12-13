package service

import (
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

// ProjectUsageRank omits all monetary fields and peer rows, even for a dry run.
func ProjectUsageRank(preview json.RawMessage, viewerID int64) (*usagestats.PrivateUsageRank, error) {
	if viewerID <= 0 {
		return nil, errors.New("invalid viewer")
	}
	var snapshot struct {
		Day     string
		GroupID int64 `json:"group_id"`
		Rows    []struct {
			Rank   int
			UserID int64 `json:"user_id"`
		}
	}
	if err := json.Unmarshal(preview, &snapshot); err != nil {
		return nil, err
	}
	for _, row := range snapshot.Rows {
		if row.UserID == viewerID && row.Rank > 0 {
			return &usagestats.PrivateUsageRank{Day: snapshot.Day, GroupID: snapshot.GroupID, Rank: row.Rank}, nil
		}
	}
	return nil, nil
}
