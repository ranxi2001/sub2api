//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestForwardOpenAIVideoCreatePath(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"absent", nil, "/v1/videos"},
		{"empty", "", "/v1/videos"},
		{"standard", "/v1/videos", "/v1/videos"},
		{"generations", "/v1/videos/generations", "/v1/videos/generations"},
		{"whitespace", " /v1/videos/generations ", "/v1/videos/generations"},
	} {
		for _, base := range []struct{ url, prefix string }{
			{"https://relay.example", ""},
			{"https://relay.example/v1/", ""},
			{"https://relay.example/proxy/v1", "/proxy"},
		} {
			t.Run(tc.name+"/"+base.url, func(t *testing.T) {
				account := openAIVideoCreatePathTestAccount()
				account.Credentials["base_url"] = base.url
				if tc.value != nil {
					account.Credentials["openai_video_create_path"] = tc.value
				}
				upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"id":"upstream-task","status":"queued"}`)}
				svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				// The downstream alias must not override the account setting.
				c, _ := grokMediaContentTestContext(http.MethodPost, "https://gateway.example/v1/videos/generations", nil)
				result, created, err := svc.ForwardOpenAIVideo(context.Background(), c, account,
					OpenAIVideoEndpointCreate, "", "", []byte(`{"model":"video-test","seconds":5}`), "application/json",
					GrokMediaRequestInfo{Model: "video-test", DurationSeconds: 5})
				require.NoError(t, err)
				require.Len(t, upstream.requests, 1)
				require.Equal(t, http.MethodPost, upstream.request.Method)
				require.Equal(t, base.prefix+tc.want, upstream.request.URL.Path)
				require.Equal(t, "relay.example", upstream.request.URL.Host)
				require.Equal(t, tc.want, GetActualOpenAIUpstreamEndpoint(c))
				require.True(t, IsOpenAIVideoTaskID(result.ResponseID))
				require.Equal(t, "upstream-task", created.UpstreamTaskID)
			})
		}
	}
}

func TestForwardOpenAIVideoRejectsInvalidCreatePathBeforeSending(t *testing.T) {
	for _, value := range []any{
		"https://other.example/v1/videos", "//other.example/videos", "/v1/videos?key=secret",
		"/v1/videos#fragment", "/v1/videos/../responses", "/v1/videos/generations/", 1, true, []string{"/v1/videos"},
	} {
		account := openAIVideoCreatePathTestAccount()
		account.Credentials["openai_video_create_path"] = value
		upstream := &grokMediaContentUpstreamStub{}
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
		c, _ := grokMediaContentTestContext(http.MethodPost, "https://gateway.example/v1/videos", nil)
		_, _, err := svc.ForwardOpenAIVideo(context.Background(), c, account,
			OpenAIVideoEndpointCreate, "", "", []byte(`{"model":"video-test","seconds":5}`), "application/json",
			GrokMediaRequestInfo{Model: "video-test", DurationSeconds: 5})
		require.EqualError(t, err, "invalid openai_video_create_path: expected /v1/videos or /v1/videos/generations")
		require.Empty(t, upstream.requests)
	}
}

func openAIVideoCreatePathTestAccount() *Account {
	return &Account{
		ID: 9, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key": "upstream-key", "base_url": "https://relay.example/v1",
			"openai_capabilities": []string{"videos"},
		},
	}
}
