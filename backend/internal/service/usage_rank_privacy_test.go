//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRankPrivacyProjection(t *testing.T) {
	input := json.RawMessage(`{"day":"2026-12-13","group_id":7,"group_rate":1,"configured_floor":0.08,"max_bps":1000,"spent":9999,"rows":[{"rank":1,"user_id":12,"spent":500,"email":"other@example.test"},{"rank":2,"user_id":17,"spent":200},{"rank":3,"user_id":19,"spent":100,"estimated_rate":0.114,"target_percent":5,"manual_rate":0.125},{"rank":4,"user_id":21,"spent":50},{"rank":5,"user_id":22,"spent":49}]}`)
	v, err := ProjectUsageRank(input, 19)
	require.NoError(t, err)
	b, err := json.Marshal(v)
	require.NoError(t, err)
	require.JSONEq(t, `{"day":"2026-12-13","group_id":7,"rank":3}`, string(b))
	v, err = ProjectUsageRank(input, 29)
	require.NoError(t, err)
	require.Nil(t, v)
}
