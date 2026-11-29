//go:build unit

package handler

import (
	"context"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDeepseekToolsAdmission(t *testing.T) {
	for _, tc := range []struct {
		platform, path, endpoint string
		status                   int
		message                  string
	}{
		{"grok", "/v1/files", "files_list", 404, "not_found_error"},
		{"grok", "/v1/tools/search", "search", 404, "not_found_error"},
		{"openai", "/v1/tools/search", "search", 404, "not_found_error"},
		{"anthropic", "/v1/tools/search", "search", 404, "not_found_error"},
		{"", "/v1/tools/search", "search", 404, "not_found_error"},
		{"deepseek", "/v1/tools/search", "search", 503, "No available DeepSeek accounts"},
		{"composite", "/v1/tools/search", "search", 503, "No available DeepSeek accounts"},
		{"deepseek", "/v1/tools/search", "empty body", 400, "request body is required"},
	} {
		slots := &deepseekAdmissionCache{deepseekToolsSlotCache: deepseekToolsSlotCache{held: map[string]struct{}{}}}
		h, repo, commands := newDeepseekProxyHandler(t, 1, &deepseekTestTransport{}, service.NewConcurrencyService(slots))
		repo.accounts[0].Credentials["base_url"] = "https://unprobed.example"
		c, w := fileOwnerTestContext("POST", tc.path, `{"query":"q"}`, tc.platform, "", 7)
		endpoint := tc.endpoint
		if endpoint == "empty body" {
			endpoint = "search"
			c.Request.Body = nil
		}
		if endpoint == "files_list" {
			c.Request.Method = "GET"
		}
		h.DeepseekTools(c, endpoint)
		require.Equal(t, tc.status, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), tc.message)
		require.Zero(t, slots.acquires)
		require.Zero(t, slots.releaseCount())
		require.Zero(t, slots.outstanding())
		require.Empty(t, commands.commands)
	}
}

type deepseekToolsSlotCache struct {
	service.ConcurrencyCache
	mu       sync.Mutex
	held     map[string]struct{}
	acquires int
	releases int
}

func (c *deepseekToolsSlotCache) AcquireAccountSlot(_ context.Context, _ int64, maxConcurrency int, requestID string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.held) >= maxConcurrency {
		return false, nil
	}
	c.held[requestID] = struct{}{}
	c.acquires++
	return true, nil
}

func (c *deepseekToolsSlotCache) ReleaseAccountSlot(_ context.Context, _ int64, requestID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releases++
	delete(c.held, requestID)
	return nil
}

func (c *deepseekToolsSlotCache) outstanding() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.held)
}

func (c *deepseekToolsSlotCache) releaseCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.releases
}

func TestDeepseekAPIKeyLiteInvalidFirstFrame(t *testing.T) {
	runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
		ingressMode:             service.OpenAIWSIngressModePassthrough,
		firstPayload:            `{"type":"response.create","model":"gpt-5","input":"hello","tools":[{"type":"deepseek_web_search"}],"parallel_tool_calls":"yes","client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true"}}`,
		firstFrameCloseExpected: true, closeReason: "parallel_tool_calls to be a boolean",
	})
}
