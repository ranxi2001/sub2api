//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const audioCreate = `{"type":"content_part_buffer.create","buffer_id":"demo","content":{"type":"input_audio","format":{"type":"audio/pcm","sample_rate":16000}}}`
const audioAppend = `{"type":"content_part_buffer.append","buffer_id":"demo","data":"AQI="}`
const audioDelete = `{"type":"content_part_buffer.delete","buffer_id":"demo"}`
const audioTurn = `{"type":"response.create","model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_text","text":"listen"},{"type":"content_part_buffer_reference","buffer_id":"demo"}]}]}`

func TestOpenAIWSAudio(t *testing.T) {
	ctx := WithOpenAIWSAudio(t.Context(), 2048)
	b, _ := ctx.Value(wsAudioContextKey{}).(*wsAudioBuffers)
	_, ack, err := b.process([]byte(audioCreate), 1)
	require.NoError(t, err)
	require.EqualValues(t, 301, ack["expires_at"])
	for _, bad := range []string{audioCreate, audioTurn, strings.Replace(audioAppend, "AQI=", "!", 1), strings.Replace(audioAppend, "AQI=", base64.StdEncoding.EncodeToString(make([]byte, (256<<10)+1)), 1)} {
		_, _, err = b.process([]byte(bad), 2)
		require.Error(t, err)
	}
	for _, now := range []int64{3, 302} {
		_, ack, err = b.process([]byte(audioAppend), now)
		require.NoError(t, err)
		require.Equal(t, now+300, ack["expires_at"])
	}
	_, _, err = b.process([]byte(strings.Replace(audioTurn, `"model"`, `"stream_id":"other","model"`, 1)), 303)
	require.Error(t, err)
	b.limit = 10
	_, _, err = b.process([]byte(audioTurn), 303)
	require.Error(t, err)
	b.limit = 2048
	output, _, err := b.process([]byte(audioTurn), 304)
	require.NoError(t, err)
	require.Equal(t, "listen", gjson.GetBytes(output, "input.0.content.0.text").Str)
	require.Equal(t, "data:audio/pcm;base64,AQIBAg==", gjson.GetBytes(output, "input.0.content.1.audio_url").Str)
	require.Equal(t, int64(16000), gjson.GetBytes(output, "input.0.content.1.format.sample_rate").Int())
	require.Equal(t, 4, b.total)
	FinishOpenAIWSAudioTurn(ctx)
	require.Zero(t, b.total)
	_, _, err = b.process([]byte(audioTurn), 304)
	require.Error(t, err)
	_, _, err = b.process([]byte(audioCreate), 305)
	require.NoError(t, err)
	_, _, err = b.process([]byte(audioAppend), 605)
	require.Error(t, err)
	_, _, err = b.process([]byte(audioCreate), 606)
	require.NoError(t, err)
	_, ack, err = b.process([]byte(audioDelete), 606)
	require.NoError(t, err)
	require.Equal(t, "content_part_buffer.deleted", ack["type"])
}

func TestOpenAIWSAudioBeforeFirstAndFollowingTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		socketCtx := WithOpenAIWSAudio(ctx, 2048)
		for i := 0; i < 2; i++ {
			_, body, _, readErr := ReadOpenAIWSClientMessageWithArrival(socketCtx, conn, 3*time.Second, websocket.StatusPolicyViolation, "timeout")
			if readErr != nil {
				return
			}
			FinishOpenAIWSAudioTurn(socketCtx)
			if err := conn.Write(ctx, websocket.MessageText, body); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = c.CloseNow() }()
	for i := 0; i < 2; i++ {
		for _, step := range []struct{ frame, expected string }{{audioCreate, "content_part_buffer.created"}, {audioAppend, "content_part_buffer.appended"}, {audioTurn, "response.create"}} {
			require.NoError(t, c.Write(ctx, websocket.MessageText, []byte(step.frame)))
			_, response, err := c.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, step.expected, gjson.GetBytes(response, "type").Str)
			if step.frame == audioTurn {
				require.Contains(t, string(response), "data:audio/pcm;base64,AQI=")
			}
		}
	}
}
