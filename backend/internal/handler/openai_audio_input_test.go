//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	audioResponsesBody = `{"model":"public-alias","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`
	audioChatBody      = `{"model":"public-alias","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"UklGRg==","format":"wav"}}]}]}`
	// encoding/json accepts these field names, so the converter would forward the recording.
	audioChatUpperBody = `{"model":"public-alias","messages":[{"role":"user","CONTENT":[{"TYPE":"input_audio","INPUT_AUDIO":{"data":"UklGRg==","format":"wav"}}]}]}`
)

func audioSwitchAccounts(disabled ...bool) []service.Account {
	accounts := solToolsTestAccounts(make([]bool, len(disabled))...)
	for i := range accounts {
		accounts[i].Credentials["model_mapping"] = map[string]any{"public-alias": "gpt-6.3-astra"}
		accounts[i].Extra = map[string]any{"openai_responses_supported": true}
		if disabled[i] {
			accounts[i].Extra[service.OpenAIAudioInputDisabledExtraKey] = true
		}
	}
	return accounts
}

func sendAudioSwitchRequest(t *testing.T, h *OpenAIGatewayHandler, chat bool, body string) *httptest.ResponseRecorder {
	t.Helper()
	c, rec := newAstraProFailoverContext(t, body)
	allowMediaInput(t, c)
	if chat {
		c.Request.URL.Path = "/v1/chat/completions"
		h.ChatCompletions(c)
	} else {
		h.Responses(c)
	}
	return rec
}

func TestAudioSwitchRoutesOnlyAudioAwayFromTheAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name string
		chat bool
		body string
		want int64
	}{
		{"responses audio", false, audioResponsesBody, 2},
		{"chat audio", true, audioChatBody, 2},
		{"chat audio, other key case", true, audioChatUpperBody, 2},
		{"responses text", false, `{"model":"public-alias","input":"input_audio"}`, 1},
		{"chat text", true, `{"model":"public-alias","messages":[{"role":"user","content":"input_audio"}]}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newAstraProCapturedUpstream(astra200())
			h, _ := newSolToolsFailoverHandler(t, audioSwitchAccounts(true, false), upstream)
			rec := sendAudioSwitchRequest(t, h, tc.chat, tc.body)
			_, accountsUsed, bodies := upstream.snapshot()
			require.Equal(t, []int64{tc.want}, accountsUsed, rec.Body.String())
			if tc.want == 2 {
				require.Equal(t, "data:audio/wav;base64,UklGRg==", gjson.GetBytes(bodies[0], "input.0.content.0.audio_url").String())
			}
		})
	}
}

func TestAudioSwitchAllDisabledIsAFinal400(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, body := range map[string]string{"responses": audioResponsesBody, "chat": audioChatBody, "chat upper": audioChatUpperBody} {
		t.Run(name, func(t *testing.T) {
			upstream := newAstraProCapturedUpstream()
			h, _ := newSolToolsFailoverHandler(t, audioSwitchAccounts(true, true), upstream)
			rec := sendAudioSwitchRequest(t, h, name != "responses", body)
			_, accountsUsed, _ := upstream.snapshot()
			require.Empty(t, accountsUsed)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Equal(t, "invalid_request_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
			require.Contains(t, rec.Body.String(), "Audio input is not accepted")
			require.Empty(t, rec.Header().Get("Retry-After"))
		})
	}
}

func TestAudioSwitchKeepsCapacityErrorsRetryable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	accounts := audioSwitchAccounts(true, false)
	reset := time.Now().Add(time.Hour)
	accounts[1].RateLimitResetAt = &reset
	upstream := newAstraProCapturedUpstream()
	h, _ := newSolToolsFailoverHandler(t, accounts, upstream)
	rec := sendAudioSwitchRequest(t, h, false, audioResponsesBody)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
}

func TestAudioSwitchWebSocketCloseIsFinal(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status coderws.StatusCode
	}{
		{"audio refused", service.ErrOpenAIAudioInputUnavailable, coderws.StatusPolicyViolation},
		{"no capacity", service.ErrNoAvailableAccounts, coderws.StatusTryAgainLater},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.CloseNow() }()
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = r
				closeOpenAIWSNoAccount(c, conn, tc.err)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
			require.NoError(t, err)
			defer func() { _ = client.CloseNow() }()
			_, payload, err := client.Read(ctx)
			if tc.status == coderws.StatusPolicyViolation {
				require.NoError(t, err)
				require.EqualValues(t, 400, gjson.GetBytes(payload, "status").Int())
				require.Contains(t, gjson.GetBytes(payload, "error.message").String(), "Audio input is not accepted")
				_, _, err = client.Read(ctx)
			}
			require.Equal(t, tc.status, coderws.CloseStatus(err))
		})
	}
}
