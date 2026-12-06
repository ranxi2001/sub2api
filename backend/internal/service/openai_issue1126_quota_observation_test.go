//go:build unit && issue1077

package service

import (
	"context"
	"fmt"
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
			runIssue1126QuotaObservation(t, ctx, headers, body, tc.short, 4*time.Minute)
		})
	}
}

func TestIssue1126HTTPQuotaResetMixedWindowScope(t *testing.T) {
	for _, weekly := range []string{"primary", "secondary"} {
		t.Run(weekly+"_weekly", func(t *testing.T) {
			for _, tc := range []struct {
				name, weeklyUsed, neighbor, eventWindow string
				short                                   bool
			}{
				{"mixed_explicit_5h", "20", "exhausted", "300", false},
				{"mixed_no_event_window", "20", "exhausted", "", false},
				{"mixed_weekly99", "99", "exhausted", "", false},
				{"mixed_weekly_zero", "0", "exhausted", "", false},
				{"explicit_5h_only", "20", "", "300", false},
				{"explicit_weekly_only", "20", "", "10080", true},
				{"both_expired", "20", "expired", "", true},
				{"neighbor_low", "20", "low", "", true},
				{"neighbor_unknown", "20", "unknown", "", false},
				{"neighbor_missing_reset", "20", "missing_reset", "", false},
				{"neighbor_unidentified", "20", "unidentified", "", false},
				{"neighbor_duplicate", "20", "duplicate", "", false},
				{"event_null", "20", "", "null", false},
				{"event_string", "20", "", `"10080"`, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					headers := http.Header{}
					prefix := "x-codex-" + weekly + "-"
					headers.Set(prefix+"window-minutes", "10080")
					headers.Set(prefix+"used-percent", tc.weeklyUsed)
					headers.Set(prefix+"reset-after-seconds", "1")
					if tc.neighbor != "" {
						other := "secondary"
						if weekly == other {
							other = "primary"
						}
						prefix = "x-codex-" + other + "-"
						headers.Set(prefix+"window-minutes", "300")
						headers.Set(prefix+"used-percent", "100")
						headers.Set(prefix+"reset-after-seconds", "7200")
						switch tc.neighbor {
						case "expired":
							headers.Set(prefix+"reset-after-seconds", "1")
						case "low":
							headers.Set(prefix+"used-percent", "20")
						case "unknown":
							headers.Set(prefix+"used-percent", "invalid")
						case "missing_reset":
							headers.Del(prefix + "reset-after-seconds")
						case "unidentified":
							headers.Del(prefix + "window-minutes")
						case "duplicate":
							headers.Add(prefix+"used-percent", "100")
						}
					}
					observed := time.Now().Add(-2 * time.Second)
					ctx := context.WithValue(t.Context(), openAI429WeeklyObservedAtKey{}, observed)
					ctx = bindOpenAI429ResponseObservation(ctx, &http.Response{Request: (&http.Request{}).WithContext(ctx)}, nil)
					scope := ""
					if tc.eventWindow != "" {
						scope = `,"limit_window_minutes":` + tc.eventWindow
					}
					body := []byte(fmt.Sprintf(`{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","code":"rate_limit_exceeded","resets_in_seconds":7200%s}}}`, scope))
					runIssue1126QuotaObservation(t, ctx, headers, body, tc.short, 119*time.Minute)
				})
			}
		})
	}
}

func TestIssue1126NativeWSPassthroughObservationScope(t *testing.T) {
	observed := time.Now().Add(-2 * time.Second)
	ctx := context.WithValue(t.Context(), openAI429HTTPObservedAtKey{}, observed)
	ctx = openAI429NativeWSObservation(ctx, observed) // The same binder used after native passthrough Upgrade.
	headers := http.Header{}
	headers.Set("x-codex-primary-window-minutes", "10080")
	headers.Set("x-codex-primary-used-percent", "99")
	headers.Set("x-codex-primary-reset-after-seconds", "1")
	body := []byte(`{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`)
	runIssue1126QuotaObservation(t, ctx, headers, body, false, 4*time.Minute)
}

func runIssue1126QuotaObservation(t *testing.T, ctx context.Context, headers http.Header, body []byte, short bool, minimum time.Duration) {
	t.Helper()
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
	require.Greater(t, time.Until(repo.lastRateLimitedAt), time.Duration(0))
	require.Greater(t, time.Until(until), time.Duration(0))
	if short {
		require.Less(t, time.Until(repo.lastRateLimitedAt), time.Minute)
		require.Less(t, time.Until(until), time.Minute)
	} else {
		require.Greater(t, time.Until(repo.lastRateLimitedAt), minimum)
		require.Greater(t, time.Until(until), minimum)
	}
	require.Equal(t, original, string(body), "account cooldown must not rewrite the delivered event, usage or replay proof")
}
