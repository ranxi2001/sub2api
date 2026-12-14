//go:build unit

package apicompat

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"testing"
)

func TestAstraChatAudio(t *testing.T) {
	for format, mime := range map[string]string{"wav": "audio/wav", "mp3": "audio/mpeg", "ogg": ""} {
		req := &ChatCompletionsRequest{Model: "gpt-6.3-astra", Messages: []ChatMessage{{Role: "user", Content: json.RawMessage(`[{"type":"text","text":"listen"},{"type":"input_audio","input_audio":{"format":"` + format + `","data":"AQID"}}]`)}}}
		out, err := ChatCompletionsToResponses(req)
		if mime == "" {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, "data:"+mime+";base64,AQID", gjson.GetBytes(out.Input, "0.content.1.audio_url").String())
		require.Equal(t, "listen", gjson.GetBytes(out.Input, "0.content.0.text").String())
		_, err = ChatCompletionsToResponsesForAnthropic(req, 0)
		require.Error(t, err)
	}
}
