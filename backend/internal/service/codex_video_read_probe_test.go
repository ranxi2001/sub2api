package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type videoReadTestRepo struct {
	AccountRepository
	account *Account
}

func (r *videoReadTestRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r *videoReadTestRepo) ListDueVideoReadProbes(context.Context, time.Time) ([]int64, error) {
	return []int64{r.account.ID}, nil
}

func (r *videoReadTestRepo) SaveVideoReadProbe(_ context.Context, a *Account, result map[string]any) error {
	a.Extra[CodexVideoReadProbeKey] = result
	return nil
}

func TestCodexVideoReadProbe(t *testing.T) {
	account := &Account{ID: 22, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
		Credentials: map[string]any{"base_url": "https://example.com/v1", "api_key": "test-only"},
		Extra:       map[string]any{CodexVideoReadBridgeExtraKey: "auto"}}
	code, body := 400, `{"error":{"code":"invalid_multipart","message":"Request must be multipart/form-data with file and purpose fields"}}`
	upstream := &scriptedVideoUpstream{handler: func(req *http.Request, _ []byte, _ int) (*http.Response, error) {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "https://example.com/v1/files", req.URL.String())
		require.Nil(t, req.Body)
		require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
		require.Equal(t, "codex", req.Header.Get("X-Sub2API-Video-Backend"))
		require.Equal(t, "Bearer test-only", req.Header.Get("Authorization"))
		if code == 0 {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	}}
	s := &AccountTestService{accountRepo: &videoReadTestRepo{account: account}, openaiGatewayService: &OpenAIGatewayService{httpUpstream: upstream}}
	ctx := context.Background()
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead))
	s.runDueVideoReadProbes(ctx, time.Now())
	s.runDueVideoReadProbes(ctx, time.Now())
	require.Len(t, upstream.snapshot(), 1)
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead))
	result, ok := account.Extra[CodexVideoReadProbeKey].(map[string]any)
	require.True(t, ok)
	require.Equal(t, 86400, parseExtraInt(result["next_at"])-parseExtraInt(result["checked_at"]))
	account.Extra["openai_responses_supported"] = false
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead))
	delete(account.Extra, "openai_responses_supported")

	for _, status := range []int{0, 429, 503} {
		code = status
		result, err := s.ProbeCodexVideoRead(ctx, account.ID, true)
		require.NoError(t, err)
		require.Equal(t, true, result["supported"])
		require.NotEmpty(t, result["error"])
		require.Equal(t, 1800, parseExtraInt(result["next_at"])-parseExtraInt(result["checked_at"]))
	}
	code, body = 404, `{"error":{"message":"Files API is not enabled"}}`
	result, err := s.ProbeCodexVideoRead(ctx, account.ID, true)
	require.NoError(t, err)
	require.Equal(t, false, result["supported"])
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead))
	code, body = 400, `{"error":{"code":"invalid_multipart","message":"other Files endpoint"}}`
	result, err = s.ProbeCodexVideoRead(ctx, account.ID, true)
	require.NoError(t, err)
	require.NotContains(t, result, "supported")
	require.Equal(t, "unexpected", result["error"])

	count := len(upstream.snapshot())
	account.Credentials["base_url"] = "http://example.com"
	result, err = s.ProbeCodexVideoRead(ctx, account.ID, true)
	require.NoError(t, err)
	require.Equal(t, "configuration", result["error"])
	account.Credentials["base_url"] = "https://example.com"
	for _, mode := range []bool{false, true} {
		account.Extra[CodexVideoReadBridgeExtraKey] = mode
		delete(account.Extra, CodexVideoReadProbeKey)
		s.runDueVideoReadProbes(ctx, time.Now())
		require.Equal(t, mode, *account.CodexVideoReadBridgeOverride())
	}
	require.Len(t, upstream.snapshot(), count)
}
