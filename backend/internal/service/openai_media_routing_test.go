//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAIMediaCapabilityIsolation(t *testing.T) {
	s := &OpenAIGatewayService{}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	ctx := context.Background()
	input := func(part string) []byte {
		return []byte(`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[` + part + "]}]}")
	}
	video := input(`{"type":"input_video_reference","execution":"client","video_id":"clip"}`)
	audio := input(`{"type":"input_audio","audio_url":"data:audio/wav;base64,AA=="}`)
	hosted := input(`{"type":"input_video_reference","execution":"server","file_id":"file-a"}`)
	key := mediaCacheKey(account, "gpt-6.3-astra", mediaClientVideo)
	s.mediaCapabilities.remember(account, "gpt-6.3-astra", mediaClientVideo)
	route := s.WithOpenAIMediaRequest(ctx, video)
	require.False(t, mediaRouteAllows(route, account, "gpt-6.3-astra"))
	require.True(t, openAIMediaRouteExcluded(route))
	require.True(t, mediaRouteAllows(route, account, "another-model"))
	for _, body := range [][]byte{audio, hosted, input(`{"type":"input_text","text":"video_read input_audio"}`)} {
		require.True(t, mediaRouteAllows(s.WithOpenAIMediaRequest(ctx, body), account, "gpt-6.3-astra"))
	}
	require.False(t, openAIWSInitialInputCanReplay(ctx, hosted, true))
	require.False(t, openAIWSInitialInputCanReplay(ctx, []byte(`{"input":[{"type":"video_read_call_output","call_id":"v"}]}`), true))
	s.mediaCapabilities.until[key] = time.Now().Add(-time.Minute)
	require.True(t, mediaRouteAllows(route, account, "gpt-6.3-astra"))
	s.mediaCapabilities.remember(account, "", mediaUpload)
	require.False(t, mediaRouteAllows(s.WithOpenAIFileUpload(ctx), account, ""))
	require.True(t, mediaRouteAllows(ctx, account, ""))
}

func TestOpenAIMediaRejectionRequiresProviderAndMatchingRequest(t *testing.T) {
	for _, tc := range []struct {
		status         int
		message        string
		required, want openAIMediaCapability
	}{
		{400, "Unsupported tool type: video_read", mediaClientVideo, mediaClientVideo},
		{400, "This route does not support video_read.", mediaHostedVideo, mediaHostedVideo},
		{400, "Unsupported tool type: video_read_extra", mediaClientVideo, 0},
		{400, "Unsupported tool type: video_read", mediaAudio, 0},
		{429, "Unsupported tool type: video_read", mediaClientVideo, 0},
		{400, "Unsupported content type: input_audio", mediaAudio, mediaAudio},
		{400, "This route does not support video audio", mediaClientVideo | mediaSoundtrack, mediaSoundtrack},
	} {
		body, err := json.Marshal(map[string]any{"error": map[string]string{"message": tc.message, "type": "invalid_request_error"}})
		require.NoError(t, err)
		require.Equal(t, tc.want, mediaRejection(tc.status, body, tc.required), tc.message)
	}
}

func TestOpenAIFileCreateCapabilityEvidence(t *testing.T) {
	for _, tc := range []struct {
		status  int
		message string
		want    bool
	}{
		{400, "未指定模型名称，模型名称不能为空 (request id: demo-123)", true}, {400, "file exceeds upload limit", false}, {400, "invalid purpose", false}, {408, "model name is required", false}, {429, "model name is required", false}, {500, "model name is required", false}, {404, "", true}, {405, "", true}, {501, "", true},
	} {
		body, err := json.Marshal(map[string]any{"error": map[string]string{"message": tc.message}})
		require.NoError(t, err)
		require.Equal(t, tc.want, openAIFileCreateUnsupported(tc.status, body), tc.message)
	}
}

func TestOpenAIMediaEventFailoverBoundaries(t *testing.T) {
	s := &OpenAIGatewayService{}
	a := &Account{ID: 41, Type: AccountTypeAPIKey, Platform: PlatformOpenAI}
	const model = "gpt-6.3-astra"
	event := []byte(`{"type":"response.failed","response":{"error":{"type":"invalid_request_error","message":"This route does not support video_read."}}}`)
	for _, tc := range []struct {
		name, input      string
		fresh, wantRetry bool
	}{
		{"client first", `[{"role":"user","content":[{"type":"input_video_reference","execution":"client","video_id":"clip"}]}]`, true, true},
		{"owner file", `[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"file-x"}]}]`, true, false},
		{"read receipt", `[{"type":"video_read_call_output","execution":"client","call_id":"call-x","output":{"audio":{"audio_url":"data:audio/wav;base64,AA=="}}}]`, true, false},
		{"after client output", `[{"role":"user","content":[{"type":"input_video_reference","execution":"client","video_id":"clip"}]}]`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := s.WithOpenAIMediaRequest(t.Context(), []byte(`{"model":"gpt-6.3-astra","input":`+tc.input+"}"))
			err := s.observeMediaEvent(ctx, nil, a, model, nil, event, tc.fresh)
			require.NotNil(t, err)
			require.Equal(t, tc.wantRetry, err.ShouldRetryNextAccount())
			require.False(t, err.ShouldReportAccountScheduleFailure())
		})
	}
}
