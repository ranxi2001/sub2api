//go:build unit

package handler

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagebridge"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

var bridgePNG = base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfixture"))

func imageBridgeContext(path string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path+"?key=secret", strings.NewReader("{}"))
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.ClientRequestID, "req"))
	return c, rec
}

func TestServeImagesViaGeminiCallsOncePerPicture(t *testing.T) {
	answer := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + bridgePNG + `"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":100}}`
	for _, stream := range []bool{false, true} {
		c, rec := imageBridgeContext("/v1/images/generations")
		original, client := c.Request, c.Writer
		var ids, params []string
		serve := func(c *gin.Context) {
			ids = append(ids, c.Request.Context().Value(ctxkey.ClientRequestID).(string))
			params = append(params, c.Param("modelAction"))
			body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
			require.NoError(t, err)
			require.Equal(t, "a cat", gjson.GetBytes(body, "contents.0.parts.0.text").String())
			c.Header("X-Request-Id", ids[len(ids)-1])
			c.Data(http.StatusOK, "application/json", []byte(answer))
		}
		serveImagesViaGemini(c, &service.OpenAIImagesRequest{Stream: stream}, imagebridge.Request{Model: "gemini-3-pro-image", N: 2},
			[]byte(`{"contents":[{"parts":[{"text":"a cat"}]}]}`), serve)
		require.Equal(t, []string{"req", "req-2"}, ids, "each picture is billed under its own request ID")
		require.Equal(t, "/gemini-3-pro-image:generateContent", params[0])
		require.Same(t, original, c.Request)
		require.Same(t, client, c.Writer)
		require.Equal(t, "req", rec.Header().Get("X-Request-Id"))
		if stream {
			require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
			require.Equal(t, 2, strings.Count(rec.Body.String(), "event: image_generation.completed"))
		} else {
			require.Len(t, gjson.Get(rec.Body.String(), "data").Array(), 2)
			require.Equal(t, bridgePNG, gjson.Get(rec.Body.String(), "data.0.b64_json").String())
		}
	}
}

func TestServeImagesViaGeminiErrors(t *testing.T) {
	for _, tc := range []struct {
		status, want int
		body, text   string
	}{
		{429, 429, `{"error":{"code":429,"message":"slow down","status":"RESOURCE_EXHAUSTED"}}`, "slow down"},
		{200, 400, `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`, "moderation_blocked"},
	} {
		c, rec := imageBridgeContext("/v1/images/generations")
		missing := false
		serveImagesViaGemini(c, &service.OpenAIImagesRequest{}, imagebridge.Request{Model: "m", N: 1}, []byte(`{}`), func(c *gin.Context) {
			c.Data(tc.status, "application/json", []byte(tc.body))
			missing = bridgedImageMissing(c)
		})
		require.Equal(t, tc.want, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), tc.text)
		require.Equal(t, tc.status == 200, missing, "an answer without a picture is not billed")
	}
}

func TestServeGeminiViaImages(t *testing.T) {
	for _, stream := range []bool{false, true} {
		c, rec := imageBridgeContext("/v1beta/models/gpt-image-2:generateContent")
		serveGeminiViaImages(c, "gpt-image-2", "/v1/images/generations", "application/json", []byte(`{"prompt":"a cat"}`), stream, func(c *gin.Context) {
			require.Equal(t, "/v1/images/generations", c.Request.URL.Path)
			require.Empty(t, c.Request.URL.RawQuery, "the client's key must not travel in the query")
			c.Data(http.StatusOK, "application/json", []byte(`{"data":[{"b64_json":"`+bridgePNG+`"}]}`))
		}, func(context.Context, *imagebridge.Result) {})
		require.Equal(t, http.StatusOK, rec.Code)
		body := strings.TrimPrefix(rec.Body.String(), "data: ")
		require.Equal(t, stream, body != rec.Body.String())
		require.Equal(t, bridgePNG, gjson.Get(body, "candidates.0.content.parts.0.inlineData.data").String())
	}
	c, rec := imageBridgeContext("/v1beta/models/gpt-image-2:generateContent")
	serveGeminiViaImages(c, "gpt-image-2", "/v1/images/generations", "application/json", []byte(`{}`), false, func(c *gin.Context) {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "bad prompt"}})
	}, func(context.Context, *imagebridge.Result) {})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "INVALID_ARGUMENT", gjson.Get(rec.Body.String(), "error.status").String())
}

func TestImageBridgeLeavesNativeGroupsAlone(t *testing.T) {
	c, _ := imageBridgeContext("/v1/images/generations")
	require.False(t, ServeImagesViaGemini(c, service.PlatformOpenAI, nil, nil))
	require.False(t, ServeImagesViaGemini(c, service.PlatformAnthropic, nil, nil))
	require.False(t, ServeGeminiViaImages(c, service.PlatformGemini, nil))
}
