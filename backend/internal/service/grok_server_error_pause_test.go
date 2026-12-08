//go:build unit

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

// Fictional xAI-style bodies; no production data.
const (
	grokServerErrorBody      = `{"error":{"message":"Internal error during token generation","type":"server_error"}}`
	grokEmptyOutputErrorBody = `{"error":{"message":"empty model output","code":"empty_upstream"}}`
	grokCapacityErrorBody    = `{"error":{"message":"The model is at capacity, please retry","type":"server_error"}}`
)

func TestSkipGrokServerErrorPausePreservesLegacyAndNonGrok(t *testing.T) {
	legacy := &Account{Platform: PlatformGrok, Extra: map[string]any{"grok_skip_server_error_pause": "true"}}
	missing := &Account{Platform: PlatformGrok}
	enabled := &Account{Platform: PlatformGrok, Extra: map[string]any{"grok_skip_server_error_pause": true}}
	forbiddenOnly := &Account{Platform: PlatformGrok, Extra: map[string]any{"grok_skip_forbidden_pause": true}}
	other := &Account{Platform: PlatformOpenAI, Extra: map[string]any{"grok_skip_server_error_pause": true}}

	require.False(t, legacy.SkipGrokServerErrorPause())
	require.False(t, missing.SkipGrokServerErrorPause())
	require.True(t, enabled.SkipGrokServerErrorPause())
	require.False(t, forbiddenOnly.SkipGrokServerErrorPause(), "the 403 opt-out must not imply the 5xx opt-out")
	require.False(t, other.SkipGrokServerErrorPause())
	require.False(t, enabled.SkipGrokForbiddenPause(), "the 5xx opt-out must not imply the 403 opt-out")
}

func TestClassifyGrokInternalTokenGenerationErrorIsServerClass(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		decision := classifyGrokUpstreamFailure(status, []byte(grokServerErrorBody), "grok-4.6")
		require.Equal(t, GrokFailureServer, decision.Class, "status %d", status)
		require.True(t, decision.ShouldFailover)
	}
}

func TestHandleGrokServerErrorOptOutSkipsAccountPause(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		repo := &grokQuotaAccountRepo{}
		svc := &OpenAIGatewayService{accountRepo: repo}
		account := &Account{
			ID:       880500 + int64(status),
			Platform: PlatformGrok,
			Type:     AccountTypeOAuth,
			Extra:    map[string]any{"grok_skip_server_error_pause": true},
		}

		svc.handleGrokAccountUpstreamError(context.Background(), account, status, nil, []byte(grokServerErrorBody))

		require.Zero(t, repo.tempUnschedCalls, "status %d", status)
		require.Zero(t, repo.rateLimitedCalls, "status %d", status)
		require.False(t, svc.isOpenAIAccountRuntimeBlocked(account), "status %d", status)
	}
}

func TestHandleGrokServerErrorLegacyStillPausesTwoMinutes(t *testing.T) {
	repo := &grokQuotaAccountRepo{}
	svc := &OpenAIGatewayService{accountRepo: repo}
	account := &Account{ID: 880510, Platform: PlatformGrok, Type: AccountTypeOAuth}
	before := time.Now()

	svc.handleGrokAccountUpstreamError(context.Background(), account, http.StatusBadGateway, nil, []byte(grokServerErrorBody))

	require.True(t, svc.isOpenAIAccountRuntimeBlocked(account))
	require.Equal(t, 1, repo.tempUnschedCalls)
	require.Equal(t, "grok upstream temporary error", repo.lastTempUnschedReason)
	require.WithinDuration(t, before.Add(2*time.Minute), repo.lastTempUnschedUntil, time.Second)
}

func TestHandleGrokServerErrorOptOutKeepsOtherClassifications(t *testing.T) {
	optOut := map[string]any{"grok_skip_server_error_pause": true}

	t.Run("empty model output still pauses", func(t *testing.T) {
		repo := &grokQuotaAccountRepo{}
		svc := &OpenAIGatewayService{accountRepo: repo}
		account := &Account{ID: 880520, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: optOut}

		svc.handleGrokAccountUpstreamError(context.Background(), account, http.StatusBadGateway, nil, []byte(grokEmptyOutputErrorBody))

		require.Equal(t, 1, repo.tempUnschedCalls)
		require.Equal(t, "grok empty model output", repo.lastTempUnschedReason)
	})

	t.Run("credential 401 still pauses", func(t *testing.T) {
		repo := &grokQuotaAccountRepo{}
		svc := &OpenAIGatewayService{accountRepo: repo}
		account := &Account{ID: 880521, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: optOut}

		svc.handleGrokAccountUpstreamError(context.Background(), account, http.StatusUnauthorized, nil, nil)

		require.Equal(t, 1, repo.tempUnschedCalls)
		require.Equal(t, "grok credentials unauthorized", repo.lastTempUnschedReason)
	})

	t.Run("model capacity stays model scoped", func(t *testing.T) {
		accountID := int64(880522)
		t.Cleanup(func() { clearGrokModelQuotaBlocksForAccount(accountID) })
		repo := &grokQuotaAccountRepo{}
		svc := &OpenAIGatewayService{accountRepo: repo}
		account := &Account{ID: accountID, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: optOut}

		decision := classifyGrokUpstreamFailure(http.StatusServiceUnavailable, []byte(grokCapacityErrorBody), "grok-4.6")
		require.Equal(t, GrokFailureModelCapacity, decision.Class)
		svc.handleGrokAccountUpstreamError(
			withGrokTeamRateLimitModel(context.Background(), "grok-4.6"),
			account, http.StatusServiceUnavailable, nil, []byte(grokCapacityErrorBody),
		)

		require.Zero(t, repo.tempUnschedCalls)
		require.False(t, svc.isOpenAIAccountRuntimeBlocked(account))
	})

	t.Run("403 keeps its own opt-out", func(t *testing.T) {
		repo := &grokQuotaAccountRepo{}
		svc := &OpenAIGatewayService{accountRepo: repo}
		account := &Account{ID: 880523, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: optOut}

		svc.handleGrokAccountUpstreamError(
			context.Background(), account, http.StatusForbidden, nil,
			[]byte(`{"code":"permission-denied","error":"Access to the chat endpoint is denied"}`),
		)

		require.Equal(t, 1, repo.tempUnschedCalls)
		require.Equal(t, "grok access or entitlement denied", repo.lastTempUnschedReason)
	})
}

func TestObserveGrokTestServerErrorRespectsOptOut(t *testing.T) {
	newResp := func(status int, body string) *http.Response {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	}

	t.Run("opt-out skips pause and restores body", func(t *testing.T) {
		repo := &grokQuotaAccountRepo{}
		svc := &AccountTestService{accountRepo: repo}
		account := &Account{ID: 880530, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: map[string]any{"grok_skip_server_error_pause": true}}
		resp := newResp(http.StatusBadGateway, grokServerErrorBody)

		svc.observeGrokTestResponse(context.Background(), account, resp)

		require.Zero(t, repo.tempUnschedCalls)
		restored, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Contains(t, string(restored), "token generation")
	})

	t.Run("legacy keeps two minute pause", func(t *testing.T) {
		repo := &grokQuotaAccountRepo{}
		svc := &AccountTestService{accountRepo: repo}
		account := &Account{ID: 880531, Platform: PlatformGrok, Type: AccountTypeOAuth}
		before := time.Now()

		svc.observeGrokTestResponse(context.Background(), account, newResp(http.StatusBadGateway, grokServerErrorBody))

		require.Equal(t, 1, repo.tempUnschedCalls)
		require.Equal(t, "grok upstream temporary error", repo.lastTempUnschedReason)
		require.WithinDuration(t, before.Add(2*time.Minute), repo.lastTempUnschedUntil, time.Second)
	})

	t.Run("opt-out keeps empty output pause", func(t *testing.T) {
		repo := &grokQuotaAccountRepo{}
		svc := &AccountTestService{accountRepo: repo}
		account := &Account{ID: 880532, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: map[string]any{"grok_skip_server_error_pause": true}}

		svc.observeGrokTestResponse(context.Background(), account, newResp(http.StatusBadGateway, grokEmptyOutputErrorBody))

		require.Equal(t, 1, repo.tempUnschedCalls)
	})
}
