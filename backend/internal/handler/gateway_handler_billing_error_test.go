package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBillingErrorDetails_MapsGroupRPMExceededToTooManyRequests(t *testing.T) {
	status, code, msg, retryAfter := billingErrorDetails(service.ErrGroupRPMExceeded)
	require.Equal(t, http.StatusTooManyRequests, status)
	require.Equal(t, "rate_limit_exceeded", code)
	require.NotEmpty(t, msg)
	require.Greater(t, retryAfter, 0, "RPM exceeded should return positive Retry-After")
	require.LessOrEqual(t, retryAfter, 60)
}

func TestBillingErrorDetails_MapsUserRPMExceededToTooManyRequests(t *testing.T) {
	status, code, msg, retryAfter := billingErrorDetails(service.ErrUserRPMExceeded)
	require.Equal(t, http.StatusTooManyRequests, status)
	require.Equal(t, "rate_limit_exceeded", code)
	require.NotEmpty(t, msg)
	require.Greater(t, retryAfter, 0, "RPM exceeded should return positive Retry-After")
	require.LessOrEqual(t, retryAfter, 60)
}

func TestBillingErrorDetails_APIKeyRateLimitStillMaps(t *testing.T) {
	// 回归保护：加 RPM 分支后不应影响已有 APIKey rate limit 的映射。
	for _, err := range []error{
		service.ErrAPIKeyRateLimit5hExceeded,
		service.ErrAPIKeyRateLimit1dExceeded,
		service.ErrAPIKeyRateLimit7dExceeded,
	} {
		status, code, _, _ := billingErrorDetails(err)
		require.Equal(t, http.StatusTooManyRequests, status, "status for %v", err)
		require.Equal(t, "rate_limit_exceeded", code)
	}
}

func TestBillingErrorDetails_BillingServiceUnavailableMapsTo503(t *testing.T) {
	status, code, _, retryAfter := billingErrorDetails(service.ErrBillingServiceUnavailable)
	require.Equal(t, http.StatusServiceUnavailable, status)
	require.Equal(t, "billing_service_error", code)
	require.Equal(t, 0, retryAfter, "non-RPM errors should not set Retry-After")
}

func TestBillingErrorDetails_UserBalanceIsExplicit(t *testing.T) {
	status, code, msg, _ := billingErrorDetails(service.ErrInsufficientBalance)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, "billing_error", code)
	require.Equal(t, service.InsufficientUserBalanceMessage, msg)
}

func TestExtractQuotaResetSeconds_T19_HappyPath(t *testing.T) {
	err := service.ErrUserPlatformDailyQuotaExhausted.WithMetadata(map[string]string{
		"window_resets_at": time.Now().Add(10 * time.Second).UTC().Format(time.RFC3339),
	})
	got := extractQuotaResetSeconds(err)
	if got < 10 || got > 11 {
		t.Errorf("T19: got %d, want 10 or 11 (math.Ceil boundary)", got)
	}
}

func TestExtractQuotaResetSeconds_T20_NoMetadataFallback(t *testing.T) {
	if got := extractQuotaResetSeconds(errors.New("naked error")); got != 60 {
		t.Errorf("T20: got %d, want 60 fallback", got)
	}
}

func TestExtractQuotaResetSeconds_T21_BadFormatFallback(t *testing.T) {
	err := service.ErrUserPlatformDailyQuotaExhausted.WithMetadata(map[string]string{
		"window_resets_at": "not-a-time",
	})
	if got := extractQuotaResetSeconds(err); got != 60 {
		t.Errorf("T21: got %d, want 60 fallback", got)
	}
}

func TestExtractQuotaResetSeconds_T22_PastResetFallsBackToDefault(t *testing.T) {
	// 当 window_resets_at 已过去时返回 fallback (60s) 而非 1s：
	// 1 秒会导致客户端立即重试仍触发限额的退避循环；
	// 60s 让客户端按常规节奏退避，cache/DB 自愈期间不会反复打抖。
	err := service.ErrUserPlatformDailyQuotaExhausted.WithMetadata(map[string]string{
		"window_resets_at": time.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339),
	})
	if got := extractQuotaResetSeconds(err); got != 60 {
		t.Errorf("T22: got %d, want 60 (fallback on past reset)", got)
	}
}

func TestBillingErrorDetails_T10_QuotaExhaustedReturns429WithRetryAfter(t *testing.T) {
	// quota 超限映射 429 + Retry-After（RFC 6585 / 与 RPM 一致），
	// 让 SDK（OpenAI 兼容客户端等）能按 Retry-After 自动退避。
	// 旧实现用 403 导致客户端不退避直接报错。
	// 三个窗口共用同一映射分支，循环覆盖避免漏测某个窗口的 status/code。
	cases := []struct {
		name string
		err  error
	}{
		{"daily", service.ErrUserPlatformDailyQuotaExhausted.WithMetadata(map[string]string{
			"window_resets_at": time.Now().Add(60 * time.Minute).UTC().Format(time.RFC3339),
		})},
		{"weekly", service.ErrUserPlatformWeeklyQuotaExhausted.WithMetadata(map[string]string{
			"window_resets_at": time.Now().Add(60 * time.Minute).UTC().Format(time.RFC3339),
		})},
		{"monthly", service.ErrUserPlatformMonthlyQuotaExhausted.WithMetadata(map[string]string{
			"window_resets_at": time.Now().Add(60 * time.Minute).UTC().Format(time.RFC3339),
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, code, _, retryAfter := billingErrorDetails(tc.err)
			if status != http.StatusTooManyRequests {
				t.Errorf("status = %d, want 429", status)
			}
			if code != "rate_limit_exceeded" {
				t.Errorf("code = %q, want rate_limit_exceeded", code)
			}
			if retryAfter < 3599 || retryAfter > 3601 {
				t.Errorf("retryAfter = %d, want ~3600", retryAfter)
			}
		})
	}
}

func TestAPIKeyDailyLimitMidnight(t *testing.T) {
	midnight := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	before := midnight.Add(-time.Millisecond)
	msg, seconds := apiKeyDailyLimitDetails(before)
	require.Contains(t, msg, "北京时间 2027-01-01 00:00")
	require.Equal(t, 1, seconds)
	msg, seconds = apiKeyDailyLimitDetails(midnight)
	require.Contains(t, msg, "北京时间 2027-01-02 00:00")
	require.Equal(t, 86400, seconds)

	firstUse := midnight.Add(-2 * time.Hour)
	data := &service.APIKeyRateLimitData{Window1dStart: &firstUse, Usage1d: 11}
	entry := apiKeyDailyUsageEntry(10, data, before)
	require.Equal(t, 11.0, entry["used"])
	require.Equal(t, 0.0, entry["remaining"])
	resetAt, ok := entry["reset_at"].(time.Time)
	require.True(t, ok, "reset_at must be a time.Time")
	require.Equal(t, "2027-01-01T00:00:00+08:00", resetAt.Format(time.RFC3339))
	for _, start := range []*time.Time{&firstUse, nil} {
		data.Window1dStart = start
		entry = apiKeyDailyUsageEntry(10, data, midnight)
		require.Equal(t, 0.0, entry["used"])
		require.Equal(t, 10.0, entry["remaining"])
		windowStart, ok := entry["window_start"].(time.Time)
		require.True(t, ok, "window_start must be a time.Time")
		resetAt, ok := entry["reset_at"].(time.Time)
		require.True(t, ok, "reset_at must be a time.Time")
		require.True(t, midnight.Equal(windowStart))
		require.True(t, midnight.Add(24*time.Hour).Equal(resetAt))
	}
}

func TestAPIKeyDailyLimitProtocols(t *testing.T) {
	err := fmt.Errorf("billing: %w", service.ErrAPIKeyRateLimit1dExceeded)
	status, code, msg, seconds := billingErrorDetails(err)
	require.Equal(t, http.StatusTooManyRequests, status)
	require.Equal(t, "rate_limit_exceeded", code)
	require.Contains(t, msg, "每日额度已耗尽")
	require.Positive(t, seconds)
	require.LessOrEqual(t, seconds, 86400)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	writeGeminiCachedContentBillingError(c, err)
	require.Equal(t, http.StatusTooManyRequests, w.Code)
	retry, parseErr := strconv.Atoi(w.Header().Get("Retry-After"))
	require.NoError(t, parseErr)
	require.Positive(t, retry)
	require.Contains(t, w.Body.String(), "RESOURCE_EXHAUSTED")
	require.Contains(t, w.Body.String(), "北京时间")

	reason := openAIBillingCloseReason(err)
	require.Contains(t, reason, "北京时间")
	require.LessOrEqual(t, len(reason), 120)
	for _, other := range []error{service.ErrAPIKeyRateLimit5hExceeded, service.ErrAPIKeyRateLimit7dExceeded} {
		_, _, _, retry := billingErrorDetails(other)
		require.Zero(t, retry)
		require.Equal(t, "billing check failed", openAIBillingCloseReason(other))
	}
}
