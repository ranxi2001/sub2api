//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRankPrivacyProjection(t *testing.T) {
	input := json.RawMessage(`{"day":"2026-12-13","group_id":7,"group_rate":1,"configured_floor":0.08,"margin_reduction_bps":1000,"spent":9999,"rows":[{"rank":1,"user_id":12,"spent":500,"email":"other@example.test"},{"rank":2,"user_id":17,"spent":200},{"rank":3,"user_id":19,"spent":100,"estimated_rate":0.114,"margin_reduction_percent":5,"manual_rate":0.125},{"rank":4,"user_id":21,"spent":50},{"rank":5,"user_id":22,"spent":49}]}`)
	v, err := ProjectUsageRank(input, 19)
	require.NoError(t, err)
	b, err := json.Marshal(v)
	require.NoError(t, err)
	require.JSONEq(t, `{"day":"2026-12-13","group_id":7,"rank":3}`, string(b))
	v, err = ProjectUsageRank(input, 29)
	require.NoError(t, err)
	require.Nil(t, v)
}

func TestPrivateRankDistributionIsCoarseAndSuppressesSparseCohorts(t *testing.T) {
	// Twenty payers, two sparse neighbours combined. Ties use the least flattering end of the tied block.
	bins := []spendBin{{0, 2, 0}, {1, 4, 0}, {2, 8, 200}, {3, 6, 400}}
	chart := privateRankChart(bins, 3, 3)
	require.NotNil(t, chart)
	require.Equal(t, 20, chart.TopPercent)
	require.Equal(t, 2, chart.OwnBin)
	payload, err := json.Marshal(chart)
	require.NoError(t, err)
	require.JSONEq(t, `{"top_percent":20,"own_bin":2,"bars":[3,4,3],"points":[0,1,3]}`, string(payload))
	require.Nil(t, privateRankChart([]spendBin{{0, 9, 0}, {1, 10, 30}}, 0, 2))
	require.Nil(t, privateRankChart([]spendBin{{0, 20, 50}}, 0, 1))
	tail := privateRankChart([]spendBin{{0, 10, 0}, {1, 8, 200}, {3, 2, 100}}, 3, 1)
	require.NotNil(t, tail)
	require.Len(t, tail.Bars, 2)
	require.Equal(t, 1, tail.OwnBin)
}
