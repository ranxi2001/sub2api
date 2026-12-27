//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRoutedUpstreamEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	send := func(c *gin.Context, to, custom, path string) {
		body := `{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"hi"}]}`
		req, err := http.NewRequestWithContext(context.WithoutCancel(c.Request.Context()), http.MethodPost, "https://up.example"+path, strings.NewReader(body))
		require.NoError(t, err)
		account := (&Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "k", "base_url": "https://up.example"}}).
			bindUpstreamRoute(UpstreamRoute{To: to, URL: custom})
		resp, err := sendUpstreamRoute(account, req, nil, func(base string) (string, error) { return base, nil }, func(*http.Request) (*http.Response, error) {
			return syntheticResponse(http.StatusOK, nil, []byte(`{"candidates":[{"content":{"parts":[{"text":"ok"}]}}]}`)), nil
		})
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
	newContext := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Request = c.Request.WithContext(WithClientAPIFormat(c.Request.Context(), APIProtocolAnthropic))
		return c
	}
	for _, tt := range []struct{ to, custom, path, want string }{
		{APIProtocolGemini, "", "/v1/messages", "/v1beta/models"},
		{APIProtocolGemini, "/g/{model}:generateContent", "/v1/messages", "/v1beta/models"},
		{APIProtocolChatCompletions, "/tenant/chat", "/v1/chat/completions", "/v1/chat/completions"},
		{APIProtocolResponses, "", "/proxy/v1/responses", "/v1/responses"},
		{APIFormatOpenAIImages, "", "/v1/images/edits", "/v1/images/edits"},
	} {
		c := newContext()
		require.Empty(t, RoutedUpstreamEndpoint(c))
		send(c, tt.to, tt.custom, tt.path)
		require.Equal(t, tt.want, RoutedUpstreamEndpoint(c), "%+v", tt)

		ClearOpsUpstreamEndpoint(c)
		require.Empty(t, RoutedUpstreamEndpoint(c), "the next account starts without a record")
	}

	plain, _ := gin.CreateTestContext(httptest.NewRecorder())
	require.Empty(t, RoutedUpstreamEndpoint(plain))
	ClearOpsUpstreamEndpoint(plain)
	plain.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	send(plain, APIProtocolChatCompletions, "", "/v1/chat/completions")
	require.Empty(t, RoutedUpstreamEndpoint(plain), "account tests have no customer request")
}
