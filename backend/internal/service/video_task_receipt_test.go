package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoTaskReceiptsNormalizeProtocolsWithoutExposingSources(t *testing.T) {
	for _, tc := range []struct {
		protocol, id, body, status string
		count                      int
	}{
		{"video_status", "native-job", `{"status":"done","video":{"url":"https://vidgen.x.ai/a.mp4?sig=secret","duration":8}}`, "completed", 1},
		{"openai_video_status", "video_proxy_fixture", `{"id":"video_proxy_fixture","status":"completed","data":[{"url":"https://media.example/a.mp4?sig=secret"},{"url":"https://media.example/b.mp4?sig=secret"}]}`, "completed", 2},
		{"openai_video_status", "video_proxy_wan", `{"id":"video_proxy_wan","status":"completed","url":"https://media.example/wan.mp4?sig=secret","resolution":"720p","billed_seconds":13.5}`, "completed", 1},
		{"seedance_status", "seedance:native-job", `{"id":"native-job","status":"succeeded","content":{"video_url":"https://media.example/a.mp4?sig=secret"}}`, "completed", 1},
		{"minimax_h3_status", "minimax-h3:native-job", `{"id":"native-job","status":"completed","metadata":{"url":"https://media.example/a.mp4?sig=secret"}}`, "completed", 1},
		{"openai_video_status", "video_proxy_fixture", `{"id":"video_proxy_fixture","status":"in_progress","url":"https://media.example/premature.mp4"}`, "in_progress", 0},
		{"video_status", "native-job", `{"status":"failed","error":{"message":"Bearer secret"}}`, "failed", 0},
	} {
		t.Run(tc.protocol+tc.status, func(t *testing.T) {
			task := &VideoTask{ID: "directory-fixture", TaskID: tc.id}
			receipt, err := ParseVideoTaskReceipt(task, GrokMediaEndpoint(tc.protocol), []byte(tc.body))
			require.NoError(t, err)
			require.Equal(t, tc.status, receipt.Status)
			require.Len(t, receipt.Outputs, tc.count)
			if strings.Contains(tc.body, "billed_seconds") {
				require.Nil(t, receipt.DurationSeconds, "billed input and output seconds are not output duration")
			}
			encoded, err := json.Marshal(receipt)
			require.NoError(t, err)
			for _, secret := range []string{"https://", "secret", "native-job", "video_proxy_fixture"} {
				require.NotContains(t, string(encoded), secret)
			}
		})
	}
}

func TestVideoTaskCompletionIsNotMediaAvailability(t *testing.T) {
	task := &VideoTask{ID: "directory", TaskID: "video_proxy_fixture"}
	receipt, err := ParseVideoTaskReceipt(task, OpenAIVideoEndpointStatus, []byte(`{"id":"video_proxy_fixture","status":"completed"}`))
	require.NoError(t, err)
	require.Nil(t, receipt.OutputCount)
	require.Len(t, receipt.Outputs, 1)
	require.True(t, receipt.Outputs[0].ContentProxy)
	require.Equal(t, "unverified", receipt.Outputs[0].Availability)
	_, err = ParseVideoTaskReceipt(task, OpenAIVideoEndpointStatus, []byte(`{"id":"someone-else","status":"completed"}`))
	require.Error(t, err)
}

func TestVideoTaskOutputIdentitySurvivesSignatureRotation(t *testing.T) {
	task := &VideoTask{ID: "directory", TaskID: "native-job"}
	read := func(signature string) *VideoTaskReceipt {
		r, err := ParseVideoTaskReceipt(task, GrokMediaEndpointVideoStatus, []byte(`{"status":"done","video":{"url":"https://vidgen.x.ai/a.mp4?sig=`+signature+`"}}`))
		require.NoError(t, err)
		return r
	}
	a, b := read("old"), read("new")
	require.Equal(t, a.Outputs[0].ID, b.Outputs[0].ID)
	require.NotEqual(t, a.Outputs[0].SourceURL, b.Outputs[0].SourceURL)
	require.False(t, strings.Contains(a.Outputs[0].ID, "a.mp4"))
}

func TestVideoTaskOutputQuerySelectorsCannotSwapFiles(t *testing.T) {
	task := &VideoTask{ID: "directory", TaskID: "native-job"}
	read := func(id string) *VideoTaskReceipt {
		r, err := ParseVideoTaskReceipt(task, GrokMediaEndpointVideoStatus, []byte(`{"status":"done","video":{"url":"https://vidgen.x.ai/download?id=`+id+`&sig=rotating"}}`))
		require.NoError(t, err)
		return r
	}
	require.NotEqual(t, read("one").Outputs[0].ID, read("two").Outputs[0].ID)
}

func TestVideoTaskDTOHidesNativeIdentityAndRedactsLabels(t *testing.T) {
	task := VideoTask{ID: "directory", DisplayTaskID: "video_directory", TaskID: "seedance:https://private.example/video?token=secret", AccountID: 44, UserID: 55}
	body, err := json.Marshal(task)
	require.NoError(t, err)
	for _, private := range []string{"seedance:", "private.example", "secret", "account_id", "user_id"} {
		require.NotContains(t, string(body), private)
	}
	require.Contains(t, string(body), "video_directory")
	label := VideoTaskPublicText("studio https://private.example/video?token=secret Bearer private-key sk-long-private-key")
	for _, private := range []string{"https://", "secret", "private-key"} {
		require.NotContains(t, label, private)
	}
}
