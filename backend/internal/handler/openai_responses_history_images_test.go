//go:build unit

package handler

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResponsesHistoryImagesHandler(t *testing.T) {
	newHandler := func(t *testing.T, upstream *astraProCapturedUpstream, accounts ...service.Account) *OpenAIGatewayHandler {
		t.Helper()
		if len(accounts) == 0 {
			accounts = issue715AccountsOfType(service.AccountTypeAPIKey)
		}
		h := newOpenAIResponsesFailoverTestHandler(t, upstream, accounts...)
		h.cfg.Gateway.ResponsesHistoryImages = config.ResponsesHistoryImagesConfig{
			Mode: "compact", APIKeyIDs: []int64{99}, WarnMiB: 1, CompactMiB: 2, MaxMiB: 4,
		}
		return h
	}
	pngURL := func(w, h int) string {
		t.Helper()
		img := image.NewGray(image.Rect(0, 0, w, h))
		_, err := rand.NewChaCha8([32]byte{1}).Read(img.Pix)
		require.NoError(t, err)
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.NoCompression}
		require.NoError(t, enc.Encode(&buf, img))
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	const request = `{"model":"gpt-6-astra","stream":%t,"input":%s}`
	const pair = `{"type":"function_call","call_id":"%[1]s","name":"screenshot","arguments":"{}"},` +
		`{"type":"function_call_output","call_id":"%[1]s","output":[{"type":"input_image","image_url":"%[2]s"}]}`
	latest := pngURL(16, 16)
	history := "[" + fmt.Sprintf(pair, "call_old", pngURL(3072, 768)) + "," + fmt.Sprintf(pair, "call_latest", latest) +
		`,{"type":"message","role":"user","content":"compare"}]`
	require.Greater(t, len(history), 2<<20)
	require.Less(t, len(history), 4<<20)
	userOnly := fmt.Sprintf(`[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"%s"}]}]`, pngURL(4096, 832))
	require.Greater(t, len(userOnly), 4<<20)

	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("failover/stream=%t", stream), func(t *testing.T) {
			success := astra200()
			if stream {
				success = excelBPSCompleted()
			}
			upstream := newAstraProCapturedUpstream(astra403(), success)
			h := newHandler(t, upstream)
			c, rec := newIssue715Context(t, fmt.Sprintf(request, stream, history))
			h.Responses(c)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, "compacted", rec.Header().Get("X-Responses-History-Images"))
			issue758CompletedResponse(t, rec.Body.String(), stream)
			_, ids, bodies := upstream.snapshot()
			require.ElementsMatch(t, []int64{1, 2}, ids)
			for _, body := range bodies {
				require.Less(t, len(body), 2<<20)
			}
			input := gjson.GetBytes(bodies[0], "input")
			require.True(t, input.Raw == gjson.GetBytes(bodies[1], "input").Raw, "failover changed compacted input")
			require.True(t, strings.HasPrefix(input.Get("1.output.0.image_url").String(), "data:image/png;base64,"))
			require.Equal(t, latest, input.Get("3.output.0.image_url").String())
			require.Equal(t, "compare", input.Get("4.content").String())
		})

		t.Run(fmt.Sprintf("user_image_too_large/stream=%t", stream), func(t *testing.T) {
			upstream := newAstraProCapturedUpstream()
			h := newHandler(t, upstream)
			c, rec := newIssue715Context(t, fmt.Sprintf(request, stream, userOnly))
			h.Responses(c)

			require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
			require.Equal(t, "too_large", rec.Header().Get("X-Responses-History-Images"))
			require.Equal(t, "false", rec.Header().Get("X-Should-Retry"))
			require.Equal(t, "responses_history_too_large", gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
			_, ids, _ := upstream.snapshot()
			require.Empty(t, ids)
		})
	}

	for _, tc := range []struct {
		name          string
		enabled, omit bool
		outcome       string
		status        int
	}{
		{"disabled", false, true, "", 200},
		{"warn", true, true, "warn", 200},
		{"unlisted", true, true, "", 200},
		{"shrink_only", true, false, "too_large", 413},
		{"omit", true, true, "omitted", 200},
	} {
		t.Run("deepseek/"+tc.name, func(t *testing.T) {
			// These images fit the preview dimensions already. Only explicit omission can help.
			old := pngURL(740, 740)
			var pairs []string
			for i := 0; i < 7; i++ {
				pairs = append(pairs, fmt.Sprintf(pair, fmt.Sprintf("old_%d", i), old))
			}
			pairs = append(pairs, fmt.Sprintf(pair, "latest", latest))
			body := `{"model":"deepseek-flash","stream":false,"input":[` + strings.Join(pairs, ",") + `]}`
			require.Greater(t, len(body), 4<<20)
			upstream := newAstraProCapturedUpstream(astra200())
			a := issue715AccountsOfType(service.AccountTypeAPIKey)[0]
			a.Platform = service.PlatformDeepseek
			a.Credentials = map[string]any{"api_key": "fixture", "api_protocol": service.APIProtocolResponses, "base_url": "https://relay.example"}
			h := newHandler(t, upstream, a)
			h.cfg.Gateway.ResponsesHistoryImages.EnableDeepSeek = tc.enabled
			h.cfg.Gateway.ResponsesHistoryImages.OmitOldImages = tc.omit
			if tc.name == "warn" {
				h.cfg.Gateway.ResponsesHistoryImages.Mode = "warn"
			}
			if tc.name == "unlisted" {
				h.cfg.Gateway.ResponsesHistoryImages.APIKeyIDs = []int64{777}
			}
			c, rec := newIssue715Context(t, body)
			key, _ := c.Get(string(middleware.ContextKeyAPIKey))
			key.(*service.APIKey).Group.Platform = service.PlatformDeepseek
			h.Responses(c)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.Equal(t, tc.outcome, rec.Header().Get("X-Responses-History-Images"))
			_, _, bodies := upstream.snapshot()
			if tc.status == 413 {
				require.Empty(t, bodies)
				return
			}
			require.Len(t, bodies, 1)
			require.True(t, bytes.Contains(bodies[0], []byte(latest)))
			if tc.outcome == "omitted" {
				require.LessOrEqual(t, len(bodies[0]), 4<<20)
				require.Equal(t, "input_text", gjson.GetBytes(bodies[0], "input.1.output.0.type").Str)
				require.Equal(t, 2, bytes.Count(bodies[0], []byte("Older tool image omitted")))
				// The native adapter lifts retained images out of tool results.
				require.Equal(t, 5, bytes.Count(bodies[0], []byte(old)))
				require.Equal(t, 1, bytes.Count(bodies[0], []byte(latest)))
				for i := 0; i < 7; i++ {
					require.Equal(t, 2, bytes.Count(bodies[0], []byte(fmt.Sprintf(`"call_id":"old_%d"`, i))))
				}
				t.Logf("before=%d upstream=%d calls=%d", len(body), len(bodies[0]), len(bodies))
			} else {
				require.Greater(t, len(bodies[0]), 4<<20)
			}
		})
	}
	t.Run("bps_keeps_native_image_policy", func(t *testing.T) {
		// BPS with inline image support disabled must still reject the
		// original request, rather than receiving a rewritten checkpoint.
		upstream := newAstraProCapturedUpstream()
		account := issue715Accounts()[0]
		account.Extra = map[string]any{"openai_excel_bps": true}
		h := newHandler(t, upstream, account)
		c, rec := newIssue715Context(t, fmt.Sprintf(request, false, history))
		h.Responses(c)
		require.Equal(t, "route_skipped", rec.Header().Get("X-Responses-History-Images"))
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Equal(t, "basispoints_request_invalid", gjson.GetBytes(rec.Body.Bytes(), "error.code").Str)
		_, ids, _ := upstream.snapshot()
		require.Empty(t, ids)
	})

	for _, tc := range []struct {
		name, mode, outcome string
		allowedID           int64
	}{
		{"warn", "warn", "warn", 99},
		{"not_allowlisted", "compact", "", 100},
		{"disabled", "off", "", 99},
		{"signed", "compact", "protected", 99},
		{"passthrough", "compact", "route_skipped", 99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newAstraProCapturedUpstream(astra200())
			accounts := issue715AccountsOfType(service.AccountTypeAPIKey)
			if tc.name == "passthrough" {
				accounts[1].Extra = map[string]any{"openai_passthrough": true}
			}
			h := newHandler(t, upstream, accounts...)
			h.cfg.Gateway.ResponsesHistoryImages.Mode = tc.mode
			h.cfg.Gateway.ResponsesHistoryImages.APIKeyIDs = []int64{tc.allowedID}
			c, rec := newIssue715Context(t, fmt.Sprintf(request, false, history))
			if tc.name == "signed" {
				c.Request.Header.Set("Content-Digest", "fixture")
			}
			h.Responses(c)
			require.Equal(t, tc.outcome, rec.Header().Get("X-Responses-History-Images"))

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			_, _, bodies := upstream.snapshot()
			require.Len(t, bodies, 1)
			require.JSONEq(t, history, gjson.GetBytes(bodies[0], "input").Raw)
		})
	}
}
