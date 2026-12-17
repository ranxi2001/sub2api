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

func TestOpenAIMediaExplicitModelAudioRejection(t *testing.T) {
	const msg = "Audio input is not supported by this model."
	for _, tc := range []struct {
		name, message, code, param string
		status                     int
		required, want             openAIMediaCapability
	}{
		{"audio", msg, "invalid_value", "input", 400, mediaAudio, mediaAudio},
		{"mixed", msg, "invalid_value", "input", 400, mediaAudio | mediaClientVideo, mediaAudio},
		{"image or text only", msg, "invalid_value", "input", 400, 0, 0},
		{"video track", msg, "invalid_value", "input", 400, mediaSoundtrack, 0},
		{"unrelated field", msg, "invalid_value", "instructions", 400, mediaAudio, 0},
		{"different code", msg, "unsupported_input", "input", 400, mediaAudio, 0},
		{"bad recording", "Invalid WAV header", "invalid_value", "input", 400, mediaAudio, 0},
		{"overload", msg, "invalid_value", "input", 503, mediaAudio, 0},
		{"quota", msg, "invalid_value", "input", 429, mediaAudio, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errObj := map[string]any{"message": tc.message, "code": tc.code, "type": "invalid_request_error", "param": tc.param}
			for _, payload := range []map[string]any{
				{"error": errObj},
				{"type": "error", "error": errObj},
				{"type": "response.failed", "response": map[string]any{"error": errObj}},
			} {
				b, err := json.Marshal(payload)
				require.NoError(t, err)
				require.Equal(t, tc.want, mediaRejection(tc.status, b, tc.required))
			}
		})
	}
}

func TestOpenAIMediaFailureWrapperPreservesSpecificTerminal(t *testing.T) {
	const generic = `{"code":"upstream_error","message":"Upstream request failed"}`
	bare := []byte(`{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"invalid_value","param":"input","message":"Audio input is not supported by this model."}}`)
	wrapper := []byte(`{"type":"response.failed","response":{"error":` + generic + `}}`)
	require.Equal(t, bare, mediaFailurePayload(wrapper, bare))
	require.Equal(t, wrapper, mediaFailurePayload(wrapper, nil))
	for _, s := range []string{
		`{"status":429,"response":{"error":` + generic + `}}`,
		`{"error":{"status":429},"response":{"error":` + generic + `}}`,
		`{"response":{"error":{"code":"server_is_overloaded","message":"Upstream request failed"}}}`,
		`{"response":{"error":{"code":"upstream_error","message":"Upstream request failed","status_code":503}}}`,
	} {
		require.Equal(t, []byte(s), mediaFailurePayload([]byte(s), bare))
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
