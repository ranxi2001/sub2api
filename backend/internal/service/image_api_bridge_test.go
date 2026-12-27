//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

var bridgePNG = base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfixture"))

func jsonUpstreamResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func geminiPicture() *http.Response {
	return jsonUpstreamResponse(200, `{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"image/png","data":"`+bridgePNG+`"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1290,"totalTokenCount":1300}}`)
}

func imageRouteAccount(platform string, routes ...UpstreamRoute) *Account {
	account := routedAccount(platform, routes...)
	account.Credentials["model_mapping"] = map[string]any{"gpt-image-1": "gemini-3-pro-image", "gemini-3-pro-image": "gemini-3-pro-image", "gemini-3.1-flash-image": "gpt-image-2"}
	return account
}

func forwardImagesFixture(t *testing.T, account *Account, body string, responses ...*http.Response) (*httptest.ResponseRecorder, *httpUpstreamRecorder, *OpenAIForwardResult, error) {
	t.Helper()
	upstream := &httpUpstreamRecorder{responses: responses}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	parsed, err := svc.ParseOpenAIImagesRequest(c, []byte(body))
	require.NoError(t, err)
	result, err := svc.ForwardImages(c.Request.Context(), c, account, []byte(body), parsed, "")
	return rec, upstream, result, err
}

func TestImagesRequestOnGeminiUpstream(t *testing.T) {
	account := imageRouteAccount(PlatformOpenAI, UpstreamRoute{From: []string{APIFormatOpenAIImages}, To: APIProtocolGemini})
	rec, upstream, result, err := forwardImagesFixture(t, account, `{"model":"gpt-image-1","prompt":"a cat","n":2,"size":"1536x1024"}`, geminiPicture(), geminiPicture())
	require.NoError(t, err, rec.Body.String())
	require.Len(t, upstream.requests, 2, "Gemini answers one picture per call")
	require.Equal(t, "/v1beta/models/gemini-3-pro-image:generateContent", upstream.lastReq.URL.Path)
	require.Equal(t, "route-key", upstream.lastReq.Header.Get("x-goog-api-key"))
	require.Equal(t, "a cat", gjson.GetBytes(upstream.lastBody, "contents.0.parts.0.text").String())
	require.Equal(t, "3:2", gjson.GetBytes(upstream.lastBody, "generationConfig.imageConfig.aspectRatio").String())
	require.Len(t, gjson.Get(rec.Body.String(), "data").Array(), 2)
	require.Equal(t, bridgePNG, gjson.Get(rec.Body.String(), "data.1.b64_json").String())
	require.Equal(t, 2, result.ImageCount)

	// The second picture fails: the paid one is still delivered and billed.
	rec, _, result, err = forwardImagesFixture(t, account, `{"model":"gpt-image-1","prompt":"a cat","n":2}`, geminiPicture(), jsonUpstreamResponse(500, `{"error":{"message":"overloaded"}}`))
	require.NoError(t, err, rec.Body.String())
	require.Equal(t, 1, result.ImageCount)
	require.Len(t, gjson.Get(rec.Body.String(), "data").Array(), 1)

	// Options without a counterpart are refused before anything is sent.
	_, upstream, _, err = forwardImagesFixture(t, account, `{"model":"gpt-image-1","prompt":"a cat","background":"transparent"}`)
	var invalid *OpenAIImagesModelError
	require.ErrorAs(t, err, &invalid)
	require.Contains(t, err.Error(), "transparent")
	require.Empty(t, upstream.requests)
}

func TestImagesRouteApprovesImageModels(t *testing.T) {
	request := func(model string) *OpenAIImagesRequest {
		return &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, Model: model, clientModel: model}
	}
	for _, tc := range []struct {
		route UpstreamRoute
		want  bool
	}{
		{UpstreamRoute{From: []string{APIFormatOpenAIImages}, Models: []string{"flux-*"}, To: APIFormatSame}, true},
		{UpstreamRoute{Models: []string{"flux-*"}, To: APIProtocolGemini}, true},
		{UpstreamRoute{Models: []string{"flux-*"}, To: APIFormatSame}, false},
		{UpstreamRoute{To: APIProtocolGemini}, false},
		{UpstreamRoute{Models: []string{"other"}, To: APIProtocolGemini}, false},
	} {
		account := imageRouteAccount(PlatformOpenAI, tc.route)
		require.Equal(t, tc.want, request("flux-pro").ValidateAccountModels(account, "") == nil, "%+v", tc.route)
		require.Error(t, request("gpt-6").ValidateAccountModels(account, ""), "a text model stays rejected")
	}
}

func TestGeminiImageOnImagesUpstream(t *testing.T) {
	account := imageRouteAccount(PlatformGemini, UpstreamRoute{Models: []string{"*image*"}, To: APIFormatOpenAIImages})
	forward := func(stream bool, response *http.Response) (*httptest.ResponseRecorder, *httpUpstreamRecorder, *ForwardResult, error) {
		upstream := &httpUpstreamRecorder{resp: response}
		cfg := rawChatCompletionsTestConfig()
		svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, cfg)
		svc.upstreamBridge = &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
		body := `{"contents":[{"role":"user","parts":[{"text":"a cat"}]}],"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"aspectRatio":"1:1"}}}`
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3.1-flash-image:generateContent", strings.NewReader(body))
		action := "generateContent"
		if stream {
			action = "streamGenerateContent"
		}
		result, err := svc.ForwardNative(context.Background(), c, account, "gemini-3.1-flash-image", action, stream, []byte(body))
		return rec, upstream, result, err
	}
	for _, stream := range []bool{false, true} {
		rec, upstream, result, err := forward(stream, jsonUpstreamResponse(200, `{"created":1,"data":[{"b64_json":"`+bridgePNG+`"}],"usage":{"input_tokens":10,"output_tokens":100,"total_tokens":110}}`))
		require.NoError(t, err, rec.Body.String())
		require.Equal(t, "https://relay.example/v1/images/generations", upstream.lastReq.URL.String())
		require.Equal(t, "Bearer route-key", upstream.lastReq.Header.Get("Authorization"))
		require.Equal(t, "gpt-image-2", gjson.GetBytes(upstream.lastBody, "model").String())
		require.Contains(t, rec.Body.String(), bridgePNG)
		require.Contains(t, rec.Body.String(), "candidates")
		require.Equal(t, 1, result.ImageCount)
		require.Equal(t, 10, result.Usage.InputTokens)
	}
	rec, _, _, err := forward(false, jsonUpstreamResponse(400, `{"error":{"message":"bad prompt","type":"invalid_request_error"}}`))
	require.Error(t, err)
	require.Contains(t, rec.Body.String()+err.Error(), "bad prompt")
}

func TestAccountTestFollowsUpstreamRoute(t *testing.T) {
	for _, tc := range []struct{ name, platform, model, to, path string }{
		{"claude account on chat", PlatformAnthropic, "public", APIProtocolChatCompletions, "/v1/chat/completions"},
		{"claude account on responses", PlatformAnthropic, "public", APIProtocolResponses, "/v1/responses"},
		{"claude account", PlatformAnthropic, "public", APIProtocolAnthropic, "/v1/messages"},
		{"openai account on claude", PlatformOpenAI, "public", APIProtocolAnthropic, "/v1/messages"},
		{"openai account on gemini", PlatformOpenAI, "public", APIProtocolGemini, "/v1beta/models/upstream-model:streamGenerateContent"},
		{"gemini account on chat", PlatformGemini, "public", APIProtocolChatCompletions, "/v1/chat/completions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := routedAccount(tc.platform, UpstreamRoute{To: tc.to, Auth: upstreamAuthAPIKey})
			upstream := &routeUpstream{}
			svc := &AccountTestService{accountRepo: &routeAccountRepo{account: account}, httpUpstream: upstream, cfg: rawChatCompletionsTestConfig()}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/9/test", nil)
			require.NoError(t, svc.TestAccountConnection(c, account.ID, tc.model, "", ""), rec.Body.String())
			require.Equal(t, tc.path, upstream.lastReq.URL.Path)
			require.Equal(t, "route-key", upstream.lastReq.Header.Get("api-key"))
			require.Empty(t, upstream.lastReq.Header.Get("Authorization"))
			require.Empty(t, upstream.lastReq.Header.Get("x-goog-api-key"))
			require.Contains(t, rec.Body.String(), `"success":true`)
			require.Contains(t, rec.Body.String(), tc.to)
		})
	}
}

type routeAccountRepo struct {
	AccountRepository
	account *Account
}

func (r *routeAccountRepo) GetByID(context.Context, int64) (*Account, error) {
	copied := *r.account
	return &copied, nil
}

func TestBridgedImageSizeFollowsTheMappedModel(t *testing.T) {
	const body = `{"contents":[{"role":"user","parts":[{"text":"a cat"}]}],"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"aspectRatio":"1:1","imageSize":"2K"}}}`
	for _, tt := range []struct {
		upstream string
		bridged  bool
		want     string
	}{
		{"gemini-2.5-flash-image", true, ""}, // One output size: the field is an error there.
		{"gemini-3-pro-image", true, "2K"},
		{"gemini-2.5-flash-image", false, "2K"}, // The customer's own body stays as it is.
	} {
		account := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{
			"api_key": "k", "base_url": "https://relay.example", "model_mapping": map[string]any{"nice-image": tt.upstream},
		}}
		upstream := &httpUpstreamRecorder{resp: geminiPicture()}
		svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, rawChatCompletionsTestConfig())
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/nice-image:generateContent", strings.NewReader(body))
		if tt.bridged {
			MarkBridgedImageRequest(c)
		}
		_, err := svc.ForwardNative(context.Background(), c, account, "nice-image", "generateContent", false, []byte(body))
		require.NoError(t, err)
		require.Contains(t, upstream.lastReq.URL.Path, tt.upstream)
		config := gjson.GetBytes(upstream.lastBody, "generationConfig.imageConfig")
		require.Equal(t, tt.want, config.Get("imageSize").String(), "%+v", tt)
		require.Equal(t, "1:1", config.Get("aspectRatio").String())
	}
}
