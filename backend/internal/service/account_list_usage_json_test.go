package service

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

func TestAccountListStatsLifetimeWireZero(t *testing.T) {
	raw, err := os.ReadFile("../../../frontend/src/components/account/__tests__/fixtures/lifetime-wire.json")
	require.NoError(t, err)
	var fixtures []struct {
		Name string          `json:"name"`
		Wire json.RawMessage `json:"wire"`
	}
	require.NoError(t, json.Unmarshal(raw, &fixtures))
	for _, fixture := range fixtures {
		t.Run(fixture.Name, func(t *testing.T) {
			var expected WindowStats
			require.NoError(t, json.Unmarshal(fixture.Wire, &expected))
			s := &AccountUsageService{usageLogRepo: &listUsageRepo{}}
			entry := accountLifetimeEntry{failed: true, retryAt: time.Now().Add(time.Hour)}
			now := time.Date(2026, 11, 29, 7, 0, 0, 0, time.UTC)
			if expected.LifetimeUpdatedAt != nil {
				entry.asOf = *expected.LifetimeUpdatedAt
				now = entry.asOf
				entry.stats = &usagestats.AccountStats{Tokens: expected.LifetimeTokens, Cost: expected.LifetimeCost}
				entry.failed = fixture.Name == "failed-refresh-zero"
				if expected.LifetimeStatus == "stale" {
					now = now.Add(2 * time.Minute)
				}
			}
			// Freeze background work so this test isolates the cached response contract.
			s.listStats.busy = true
			s.listStats.lifetime = map[int64]accountLifetimeEntry{1: entry}
			ws := &WindowStats{Requests: 1, Tokens: 100, Cost: 1, StandardCost: 1, UserCost: 1}
			s.attachCachedLifetime(map[int64]*WindowStats{1: ws}, []int64{1}, now)
			encoded, err := json.Marshal(ws)
			require.NoError(t, err)
			require.JSONEq(t, string(fixture.Wire), string(encoded))
		})
	}
}
