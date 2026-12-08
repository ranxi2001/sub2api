package routes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Exercise the real dispatchers after group authentication and composite
// resolution. A provider omitted from the gateway family would otherwise enter
// the generic Anthropic bridge, appending /v1/messages to its Chat base URL.
func TestProviderGroupsRouteTextEndpointsIntoCompatibleGateway(t *testing.T) {
	for _, platform := range []string{
		service.PlatformQwen, service.PlatformMiMo, service.PlatformDoubao,
		service.PlatformHunyuan, service.PlatformCommandCode,
		service.PlatformMistral, service.PlatformCline,
	} {
		for _, path := range []string{
			"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1/messages/count_tokens",
		} {
			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/stream=%t", platform, path, stream), func(t *testing.T) {
					router, hits := newOllamaCloudFamilyRouter(t, platform)
					body := fmt.Sprintf(`{"model":"qwen3.8-max","messages":[{"role":"user","content":"hello"}],"stream":%t}`, stream)
					if path == "/v1/responses" {
						body = fmt.Sprintf(`{"model":"qwen3.8-max","input":"hello","stream":%t}`, stream)
					}
					req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)

					require.Equal(t, http.StatusNoContent, w.Code)
					require.Equal(t, 1, hits.openAICompatible)
					require.Zero(t, hits.generic, "provider must not enter the generic Anthropic bridge")
					require.Zero(t, hits.grok)
				})
			}
		}
	}
}

func TestProviderFamilyKeepsGenericAndGrokCountTokensRoutes(t *testing.T) {
	for _, platform := range []string{service.PlatformAnthropic, service.PlatformGemini, service.PlatformGrok} {
		t.Run(platform, func(t *testing.T) {
			router, hits := newOllamaCloudFamilyRouter(t, platform)
			req := httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens",
				strings.NewReader(`{"model":"fixture-model","messages":[]}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, http.StatusNoContent, w.Code)
			require.Zero(t, hits.openAICompatible)
			if platform == service.PlatformGrok {
				require.Equal(t, 1, hits.grok)
				require.Zero(t, hits.generic)
			} else {
				require.Equal(t, 1, hits.generic)
				require.Zero(t, hits.grok)
			}
		})
	}
}

func TestProviderFamilyPoolIncludesQwenAndPreservesMixedPool(t *testing.T) {
	require.True(t, isCompositeOpenAIFamilyPool([]string{service.PlatformQwen}))
	require.True(t, isCompositeOpenAIFamilyPool([]string{service.PlatformQwen, service.PlatformDeepseek}))
	require.False(t, isCompositeOpenAIFamilyPool([]string{service.PlatformQwen, service.PlatformAnthropic}))
	require.False(t, isCompositeOpenAIFamilyPool([]string{service.PlatformQwen, service.PlatformGemini}))
	require.False(t, isCompositeOpenAIFamilyPool([]string{service.PlatformQwen, "unknown-provider"}))
}
