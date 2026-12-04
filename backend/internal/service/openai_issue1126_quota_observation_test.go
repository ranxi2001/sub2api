//go:build unit && issue1077

package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The existing weekly-only historical RED restores the pre-observation source.
// Keep this new caller regression in Issue1126's current-source selection; the
// original five real HTTP expiry controls remain unchanged in the weekly suite.
func TestIssue1126HTTPQuotaResetObservationScope(t *testing.T) {
	for _, tc := range []struct {
		name, transport, window, reset, used string
		expired, topLevel, short             bool
	}{
		{"no_headers", "http", "", "", "", true, false, false},
		{"expired_weekly", "http", "10080", "1", "99", true, false, true},
		{"fresh_weekly", "http", "10080", "300", "20", false, false, false},
		{"invalid_weekly", "http", "10080", "1", "invalid", true, false, false},
		{"nonweekly", "http", "300", "1", "99", true, false, false},
		{"missing_receipt", "none", "10080", "1", "20", true, false, false},
		{"native_ws", "ws", "10080", "1", "99", true, false, false},
		{"top_level", "http", "10080", "1", "99", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.window != "" {
				headers.Set("x-codex-primary-window-minutes", tc.window)
				headers.Set("x-codex-primary-used-percent", tc.used)
				headers.Set("x-codex-primary-reset-after-seconds", tc.reset)
			}
			observed := time.Now()
			if tc.expired {
				observed = observed.Add(-2 * time.Second)
			}
			ctx := context.WithValue(t.Context(), openAI429WeeklyObservedAtKey{}, observed)
			if tc.transport != "none" {
				ctx = bindOpenAI429ResponseObservation(ctx, &http.Response{Request: (&http.Request{}).WithContext(ctx)}, nil)
			}
			if tc.transport == "ws" {
				ctx = openAI429LeaseObservation(ctx, nil) // A WS lease masks inherited HTTP scope.
				ctx = context.WithValue(ctx, openAI429WeeklyObservedAtKey{}, observed)
			}
			body := []byte(`{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`)
			if tc.topLevel {
				body = []byte(`{"type":"response.failed","error":{"type":"usage_limit_reached","resets_in_seconds":300},"response":{"error":{"type":"usage_limit_reached","resets_in_seconds":7200}}}`)
			}
			original := string(body)
			account := scheduling429Account()
			account.Extra["codex_7d_used_percent"] = 20.0
			repo := &weeklyOnly429Repo{}
			rates := NewRateLimitService(repo, nil, nil, nil, nil)
			gateway := &OpenAIGatewayService{rateLimitService: rates}
			rates.SetAccountRuntimeBlocker(gateway)
			status, _ := gateway.handleOpenAIStreamTerminalAccountSideEffectsWithContext(ctx, account, body, "fixture quota refusal", headers, "gpt-5.4")
			require.Equal(t, http.StatusTooManyRequests, status)
			require.Empty(t, repo.ids, "expired evidence and low/unknown observations must not permanently disable")
			require.Equal(t, 1, repo.rateLimitedCalls)
			blocked, ok := gateway.openaiAccountRuntimeBlockUntil.Load(account.ID)
			require.True(t, ok)
			until, ok := blocked.(time.Time)
			require.True(t, ok)
			if tc.short {
				require.Less(t, time.Until(repo.lastRateLimitedAt), time.Minute)
				require.Less(t, time.Until(until), time.Minute)
			} else {
				require.Greater(t, time.Until(repo.lastRateLimitedAt), 4*time.Minute)
				require.Greater(t, time.Until(until), 4*time.Minute)
			}
			require.Equal(t, original, string(body), "account cooldown must not rewrite the delivered event, usage or replay proof")
		})
	}
}
