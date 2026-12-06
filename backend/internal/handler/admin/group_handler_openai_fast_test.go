package admin

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGroupRequestsDecodeForceOpenAIFast(t *testing.T) {
	var createReq CreateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{"name":"fast","force_openai_fast":true,"free_openai_fast":true,"free_openai_ultrafast":true}`), &createReq))
	require.True(t, createReq.ForceOpenAIFast)
	require.True(t, createReq.FreeOpenAIFast)
	require.True(t, createReq.FreeOpenAIUltrafast)

	var updateReq UpdateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{"force_openai_fast":false,"free_openai_fast":false,"free_openai_ultrafast":false}`), &updateReq))
	require.NotNil(t, updateReq.ForceOpenAIFast)
	require.False(t, *updateReq.ForceOpenAIFast)
	require.NotNil(t, updateReq.FreeOpenAIFast)
	require.NotNil(t, updateReq.FreeOpenAIUltrafast)
	require.False(t, *updateReq.FreeOpenAIFast)
	require.False(t, *updateReq.FreeOpenAIUltrafast)

	var omitted UpdateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{}`), &omitted))
	require.Nil(t, omitted.ForceOpenAIFast)
	require.Nil(t, omitted.FreeOpenAIFast)
	require.Nil(t, omitted.FreeOpenAIUltrafast)
}

func TestGroupRequestsDecodeForceOpenAIUltrafast(t *testing.T) {
	var createReq CreateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{"name":"ultrafast","force_openai_ultrafast":true}`), &createReq))
	require.True(t, createReq.ForceOpenAIUltrafast)
	require.False(t, createReq.ForceOpenAIFast)

	var updateReq UpdateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{"force_openai_fast":false,"force_openai_ultrafast":true}`), &updateReq))
	require.NotNil(t, updateReq.ForceOpenAIUltrafast)
	require.True(t, *updateReq.ForceOpenAIUltrafast)
	require.NotNil(t, updateReq.ForceOpenAIFast)
	require.False(t, *updateReq.ForceOpenAIFast)

	var omitted UpdateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{}`), &omitted))
	require.Nil(t, omitted.ForceOpenAIUltrafast)
}

func TestGroupRequestsDecodeUltrafastOAuthOnly(t *testing.T) {
	var create CreateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{"force_openai_ultrafast_oauth_only":true}`), &create))
	require.True(t, create.ForceOpenAIUltrafastOAuthOnly)
	for _, enabled := range []bool{false, true} {
		payload, err := json.Marshal(map[string]bool{"force_openai_ultrafast_oauth_only": enabled})
		require.NoError(t, err)
		var update UpdateGroupRequest
		require.NoError(t, json.Unmarshal(payload, &update))
		require.NotNil(t, update.ForceOpenAIUltrafastOAuthOnly)
		require.Equal(t, enabled, *update.ForceOpenAIUltrafastOAuthOnly)
	}
	var omitted UpdateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{}`), &omitted))
	require.Nil(t, omitted.ForceOpenAIUltrafastOAuthOnly)
}

func TestGroupRequestsDecodeFastOAuthOnly(t *testing.T) {
	var create CreateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{"force_openai_fast_oauth_only":true}`), &create))
	require.True(t, create.ForceOpenAIFastOAuthOnly)
	for _, enabled := range []bool{false, true} {
		payload, err := json.Marshal(map[string]bool{"force_openai_fast_oauth_only": enabled})
		require.NoError(t, err)
		var update UpdateGroupRequest
		require.NoError(t, json.Unmarshal(payload, &update))
		require.NotNil(t, update.ForceOpenAIFastOAuthOnly)
		require.Equal(t, enabled, *update.ForceOpenAIFastOAuthOnly)
	}
	var omitted UpdateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{}`), &omitted))
	require.Nil(t, omitted.ForceOpenAIFastOAuthOnly)
}
