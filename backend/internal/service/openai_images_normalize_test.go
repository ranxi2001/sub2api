//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func normalizedImagesPNG(t *testing.T) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	return buf.Bytes(), base64.StdEncoding.EncodeToString(buf.Bytes())
}

func forwardNormalizedImages(t *testing.T, account *Account, parsed *OpenAIImagesRequest, upstream *httpUpstreamRecorder, heartbeat bool) (*OpenAIForwardResult, error, *httptest.ResponseRecorder, *gin.Context) {
	t.Helper()
	body := []byte(`{"model":"gpt-image-2","prompt":"test"}`)
	c, w := newOpenAIImagesTestContext(t, body)
	c.Request.URL.Path = parsed.Endpoint
	if heartbeat {
		stop := StartOpenAIImagesJSONKeepalive(c, 5*time.Millisecond)
		defer stop()
		waitForOpenAIImagesJSONKeepalive(t, c)
	}
	result, err := newOpenAIImagesTestService(upstream).ForwardImages(context.Background(), c, account, body, parsed, "")
	return result, err, w, c
}

func TestNormalizeImagesResponse(t *testing.T) {
	pngBytes, b64 := normalizedImagesPNG(t)
	const link = "https://images.example.com/output.png"
	const prefix = `{"data":[{"url":"` + link + `"}]`
	const extra = `,"usage":{"input_tokens":8,"output_tokens":24},"metadata":{"trace":1234567890123456789}}`
	for _, tc := range []struct {
		name, body, format                 string
		download, urlOnly, originalCreated bool
	}{
		{name: "url only", body: " \n " + prefix + extra, download: true},
		{name: "preserve explicit URL", body: prefix + extra, format: "url", urlOnly: true},
		{name: "keep original created", body: `{"created":1700000000,"data":[{"b64_json":"` + b64 + `"}]` + extra, originalCreated: true},
		{name: "inline data URL", body: `{"data":[{"url":"data:image/png;base64,` + b64 + `"}]` + extra},
		{name: "normalize unusable created", body: `{"created":null,"data":[{"b64_json":"` + b64 + `"}]` + extra},
		{name: "only retain valid images", body: `{"data":[{"b64_json":"broken"},{"b64_json":"` + b64 + `","size":"2x2"}]` + extra},
	} {
		for _, ep := range []string{openAIImagesGenerationsEndpoint, openAIImagesEditsEndpoint} {
			t.Run(tc.name+ep, func(t *testing.T) {
				a := newOpenAIImagesAPIKeyAccount()
				a.Extra = map[string]any{"images_normalize_response": true}
				resp := b64BackfillImageResponse(http.StatusOK, "application/json", []byte(tc.body))
				resp.Header.Set("X-Request-Id", "image-request")
				upstream := &httpUpstreamRecorder{responses: []*http.Response{resp, b64BackfillImageResponse(200, "image/png", pngBytes)}}
				parsed := &OpenAIImagesRequest{Endpoint: ep, ContentType: "application/json", Model: "gpt-image-2", N: 2, ResponseFormat: tc.format}
				before := time.Now().Unix()
				result, err, w, _ := forwardNormalizedImages(t, a, parsed, upstream, false)
				require.NoError(t, err)
				require.Equal(t, 200, w.Code)
				require.Equal(t, 1, result.ImageCount)
				require.Equal(t, "image-request", result.RequestID)
				require.EqualValues(t, 8, result.Usage.InputTokens)
				out := gjson.ParseBytes(w.Body.Bytes())
				require.Len(t, out.Get("data").Array(), 1)
				require.Equal(t, "1234567890123456789", out.Get("metadata.trace").Raw)
				if tc.originalCreated {
					require.EqualValues(t, 1700000000, out.Get("created").Int())
				} else {
					require.GreaterOrEqual(t, out.Get("created").Int(), before)
					require.LessOrEqual(t, out.Get("created").Int(), time.Now().Unix())
				}
				if tc.urlOnly {
					require.Equal(t, link, out.Get("data.0.url").String())
					require.False(t, out.Get("data.0.b64_json").Exists())
				} else {
					require.Equal(t, b64, out.Get("data.0.b64_json").String())
				}
				if tc.download {
					require.Len(t, upstream.requests, 2)
					require.Equal(t, "GET", upstream.lastReq.Method)
					require.Empty(t, upstream.lastReq.Header.Get("Authorization"))
				} else {
					require.Len(t, upstream.requests, 1)
				}
			})
		}
	}
}

func TestNormalizeImagesResponseRejectsUndeliverableResults(t *testing.T) {
	pngBytes, b64 := normalizedImagesPNG(t)
	truncated := base64.StdEncoding.EncodeToString(pngBytes[:len(pngBytes)/2])
	for _, tc := range []struct {
		name, body string
		heartbeat  bool
	}{
		{"empty", "", false},
		{"processing", `{"status":"in_progress","data":[{"b64_json":"` + b64 + `"}]}`, false},
		{"repeated keys", `{"data":[{"b64_json":"` + b64 + `"}],"data":[]}`, false},
		{"ambiguous error code", `{"error":{"code":"insufficient_balance","code":"invalid"}}`, false},
		{"html", "<html>private-detail</html>", false},
		{"no images", `{"data":[],"usage":{"output_tokens":9}}`, false},
		{"not JSON", "not-json", true},
		{"corrupt", `{"data":[{"b64_json":"not-an-image!"}]}`, false},
		{"truncated image", `{"data":[{"b64_json":"` + truncated + `"}]}`, false},
		{"text not an image", `{"data":[{"b64_json":"aGVsbG8="}]}`, false},
		{"blocked address", `{"data":[{"url":"http://127.0.0.1/private-detail"}]}`, false},
		{"broken download", `{"data":[{"url":"https://images.example.com/private-detail"}]}`, false},
		{"mixed error and image", `{"error":{"code":"insufficient_balance"},"data":[{"b64_json":"` + b64 + `"}]}`, false},
		{"ambiguous charge", `{"error":{"code":"insufficient_balance"},"usage":{"output_tokens":90}}`, false},
		{"unsafe to replay", `{"error":{"message":"private-detail"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := b64BackfillAccount(true)
			a.Extra["images_normalize_response"] = true
			upstream := &httpUpstreamRecorder{responses: []*http.Response{
				b64BackfillImageResponse(200, "application/json", []byte(tc.body)),
				b64BackfillImageResponse(404, "text/plain", []byte("private-detail")),
			}}
			parsed := &OpenAIImagesRequest{Endpoint: openAIImagesEditsEndpoint, ContentType: "application/json", Model: "gpt-image-2", N: 2}
			result, err, w, c := forwardNormalizedImages(t, a, parsed, upstream, tc.heartbeat)
			require.Error(t, err)
			require.Nil(t, result)
			var fe *UpstreamFailoverError
			require.NotErrorAs(t, err, &fe)
			require.NotContains(t, err.Error(), "private-detail")
			require.NotContains(t, w.Body.String(), "private-detail")
			require.True(t, json.Valid(w.Body.Bytes()))
			require.Equal(t, "invalid_image_response", gjson.GetBytes(w.Body.Bytes(), "error.code").String())
			if tc.heartbeat {
				require.Equal(t, 200, w.Code)
				streamErr, ok := GetOpsStreamError(c)
				require.True(t, ok)
				require.Equal(t, 502, streamErr.IntendedStatus)
			} else {
				require.Equal(t, 502, w.Code)
				require.Equal(t, "false", w.Header().Get("X-Should-Retry"))
			}
			if tc.name == "broken download" {
				require.Len(t, upstream.requests, 2)
			} else {
				require.Len(t, upstream.requests, 1)
			}
		})
	}
}

func TestNormalizeImagesResponseExplicitRejection(t *testing.T) {
	a := newOpenAIImagesAPIKeyAccount()
	a.Extra = map[string]any{"images_normalize_response": true}
	resp := b64BackfillImageResponse(200, "application/json", []byte(`{"error":{"code":"insufficient_balance","message":"private-detail"}}`))
	parsed := &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, ContentType: "application/json", Model: "gpt-image-2", N: 1}
	result, err, w, _ := forwardNormalizedImages(t, a, parsed, &httpUpstreamRecorder{resp: resp}, false)
	var fe *UpstreamFailoverError
	require.ErrorAs(t, err, &fe)
	require.True(t, fe.ShouldRetryNextAccount())
	require.False(t, fe.RetryableOnSameAccount)
	require.Equal(t, OpenAIImagesInsufficientBalanceReason, fe.Reason)
	require.NotContains(t, string(fe.ResponseBody), "private-detail")
	require.Nil(t, result)
	require.Empty(t, w.Body.String())
}

func TestNormalizeImagesResponseOptInOnly(t *testing.T) {
	for _, v := range []any{nil, false, "true", true} {
		a := newOpenAIImagesAPIKeyAccount()
		a.Extra = map[string]any{"images_normalize_response": v}
		parsed := &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, Model: "gpt-image-2", ContentType: "application/json", N: 1, Stream: v == true}
		original := `{"data":[{"url":"https://images.example.com/a.png"}]}`
		resp := b64BackfillImageResponse(200, "application/json", []byte(original))
		result, err, w, _ := forwardNormalizedImages(t, a, parsed, &httpUpstreamRecorder{resp: resp}, false)
		require.NoError(t, err)
		require.Equal(t, 1, result.ImageCount)
		require.Equal(t, original, strings.TrimSpace(w.Body.String()))
	}
}

func TestNormalizeImagesResponseNativeFormats(t *testing.T) {
	var wide bytes.Buffer
	// Larger than 16 MP but within the existing 8K output tier.
	require.NoError(t, png.Encode(&wide, image.NewGray(image.Rect(0, 0, 7680, 4320))))
	for _, tc := range []struct {
		name, format string
		raw          []byte
		valid        bool
	}{
		{"8K", "png", wide.Bytes(), true},
		{"explicit SVG", "svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="1"/></svg>`), true},
		{"broken SVG", "svg", []byte(`<svg><circle>`), false},
		{"non SVG", "svg", []byte(`<html></html>`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newOpenAIImagesAPIKeyAccount()
			a.Extra = map[string]any{AccountExtraImagesNormalizeResponse: true}
			encoded := base64.StdEncoding.EncodeToString(tc.raw)
			raw := `{"data":[{"b64_json":"` + encoded + `"}]}`
			upstream := &httpUpstreamRecorder{resp: b64BackfillImageResponse(200, "application/json", []byte(raw))}
			parsed := &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, Model: "gpt-image-2", N: 1, OutputFormat: tc.format, ContentType: "application/json"}
			result, err, w, _ := forwardNormalizedImages(t, a, parsed, upstream, false)
			if tc.valid {
				require.NoError(t, err)
				require.Equal(t, 1, result.ImageCount)
				require.Equal(t, encoded, gjson.GetBytes(w.Body.Bytes(), "data.0.b64_json").String())
			} else {
				require.Error(t, err)
				require.Nil(t, result)
				require.Equal(t, 502, w.Code)
			}
		})
	}
}
