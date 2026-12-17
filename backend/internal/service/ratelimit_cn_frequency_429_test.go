//go:build unit

package service

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// 智谱 GLM Coding Plan 实测 429 文案：额度充裕时的「限频」。
const zhipuFrequencyLimitedBody = `{"error":{"code":"1302","message":"您的账户已达到速率限制，请您控制请求频率"}}`

// 智谱错误码 1305 实测 429 文案：平台服务过载，与账号额度无关。
const zhipuOverloadLimitedBody = `{"error":{"code":"1305","message":"该模型当前访问量过大，请您稍后再试"}}`

// Kimi（Moonshot）引擎过载的 429 文案（#8371）：瞬时过载，与账号额度无关。
const kimiEngineOverloadedBody = `{"error":{"message":"The engine is currently overloaded, please try again later","type":"engine_overloaded_error"}}`

// newZhipuCodingPlanAccount 构造一个智谱 Coding Plan 账号，Extra 带 5h/weekly
// 用量与重置快照（与 CNProviderQuotaService 写入的键一致）。
func newZhipuCodingPlanAccount(h5Used, weeklyUsed float64, resetIn time.Duration) *Account {
	extra := map[string]any{
		cnExtraKey(PlatformZhipu, cnExtraSuffix5hUsed):     h5Used,
		cnExtraKey(PlatformZhipu, cnExtraSuffixWeeklyUsed): weeklyUsed,
	}
	if resetIn > 0 {
		extra[cnExtraKey(PlatformZhipu, cnExtraSuffix5hReset)] = time.Now().Add(resetIn).UTC().Format(time.RFC3339)
		extra[cnExtraKey(PlatformZhipu, cnExtraSuffixWeeklyReset)] = time.Now().Add(4 * 24 * time.Hour).UTC().Format(time.RFC3339)
	}
	return &Account{
		ID:          701,
		Platform:    PlatformZhipu,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"account_mode": AccountModeCoding},
		Extra:       extra,
	}
}

func runZhipu429(service *RateLimitService, account *Account, body string) bool {
	return service.HandleUpstreamError(
		context.Background(),
		account,
		http.StatusTooManyRequests,
		http.Header{},
		[]byte(body),
	)
}

// 额度充裕 + 限频文案 → 走秒级 429 兜底，而不是冷却到 5h 窗口结束。
func TestHandleUpstreamError_ZhipuFrequency429UsesShortCooldown(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	service := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := newZhipuCodingPlanAccount(12, 4, 4*time.Hour)

	runZhipu429(service, account, zhipuFrequencyLimitedBody)

	require.Equal(t, 0, repo.setErrorCalls, "a frequency 429 must never SetError")
	require.Equal(t, 1, repo.rateLimitedCalls)
	require.Equal(t, account.ID, repo.lastRateLimitedID)
	require.WithinDuration(t, time.Now().Add(defaultRateLimit429CooldownSeconds*time.Second),
		repo.lastRateLimitedAt, 30*time.Second,
		"frequency 429 must cool down seconds, not to the 5h window reset")
}

// 智谱平台过载（1305「该模型当前访问量过大，请您稍后再试」）与账号额度无关，
// 也应走秒级 429 兜底，而不是冷却到 5h 窗口结束。
func TestHandleUpstreamError_ZhipuOverload1305UsesShortCooldown(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	service := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := newZhipuCodingPlanAccount(12, 4, 4*time.Hour)

	runZhipu429(service, account, zhipuOverloadLimitedBody)

	require.Equal(t, 0, repo.setErrorCalls, "a platform overload 429 must never SetError")
	require.Equal(t, 1, repo.rateLimitedCalls)
	require.Equal(t, account.ID, repo.lastRateLimitedID)
	require.WithinDuration(t, time.Now().Add(defaultRateLimit429CooldownSeconds*time.Second),
		repo.lastRateLimitedAt, 30*time.Second,
		"platform overload 429 must cool down seconds, not to the 5h window reset")
}

// newKimiCodingPlanAccount 构造一个 Kimi Coding Plan 账号，Extra 带 5h/weekly
// 用量与重置快照。
func newKimiCodingPlanAccount(h5Used, weeklyUsed float64, resetIn time.Duration) *Account {
	return &Account{
		ID:          702,
		Platform:    PlatformKimi,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"account_mode": AccountModeCoding},
		Extra: map[string]any{
			cnExtraKey(PlatformKimi, cnExtraSuffix5hUsed):      h5Used,
			cnExtraKey(PlatformKimi, cnExtraSuffixWeeklyUsed):  weeklyUsed,
			cnExtraKey(PlatformKimi, cnExtraSuffixMonthlyUsed): 0,
			cnExtraKey(PlatformKimi, cnExtraSuffix5hReset):     time.Now().Add(resetIn).UTC().Format(time.RFC3339),
			cnExtraKey(PlatformKimi, cnExtraSuffixWeeklyReset): time.Now().Add(4 * 24 * time.Hour).UTC().Format(time.RFC3339),
		},
	}
}

// Kimi 引擎过载（#8371）：额度充裕时走秒级 429 兜底，而不是冷却到 5h 窗口结束。
func TestHandleUpstreamError_KimiEngineOverloadedUsesShortCooldown(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	service := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := newKimiCodingPlanAccount(20, 10, 3*time.Hour)

	runZhipu429(service, account, kimiEngineOverloadedBody)

	require.Equal(t, 0, repo.setErrorCalls, "an engine overload 429 must never SetError")
	require.Equal(t, 1, repo.rateLimitedCalls)
	require.Equal(t, account.ID, repo.lastRateLimitedID)
	require.WithinDuration(t, time.Now().Add(defaultRateLimit429CooldownSeconds*time.Second),
		repo.lastRateLimitedAt, 30*time.Second,
		"engine overload 429 must cool down seconds, not to the 5h window reset")
}

// 护栏同样适用于 Kimi：快照显示窗口已接近耗尽时，过载文案也仍冷却到窗口重置点。
func TestHandleUpstreamError_KimiEngineOverloadedWithExhaustedSnapshotKeepsWindowCooldown(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	service := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := newKimiCodingPlanAccount(100, 40, 3*time.Hour)

	runZhipu429(service, account, kimiEngineOverloadedBody)

	require.Equal(t, 1, repo.rateLimitedCalls)
	require.WithinDuration(t, time.Now().Add(3*time.Hour), repo.lastRateLimitedAt, time.Minute,
		"an exhausted window must keep the window cooldown")
}

// 快照显示窗口已耗尽时，即使文案是限频，也仍然冷却到窗口重置点（护栏）。
func TestHandleUpstreamError_ZhipuFrequency429WithExhaustedSnapshotKeepsWindowCooldown(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	service := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := newZhipuCodingPlanAccount(100, 40, 2*time.Hour)

	runZhipu429(service, account, zhipuFrequencyLimitedBody)

	require.Equal(t, 0, repo.setErrorCalls)
	require.Equal(t, 1, repo.rateLimitedCalls)
	require.True(t, repo.lastRateLimitedAt.After(time.Now().Add(time.Hour)),
		"exhausted snapshot must keep cooling down to the window reset")
}

// 额度类文案（即使同时出现"速率限制"字样）不降级，仍按窗口冷却。
func TestHandleUpstreamError_ZhipuQuotaWorded429KeepsWindowCooldown(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	service := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := newZhipuCodingPlanAccount(12, 4, 2*time.Hour)
	body := `{"error":{"message":"已达速率限制：本月额度已用尽，请升级套餐"}}`

	runZhipu429(service, account, body)

	require.Equal(t, 1, repo.rateLimitedCalls)
	require.True(t, repo.lastRateLimitedAt.After(time.Now().Add(time.Hour)),
		"quota wording must not be downgraded to the short 429 cooldown")
}

// 余额不足文案仍走原有的临时停调路径，不受本次改动影响。
func TestHandleUpstreamError_ZhipuInsufficientBalance429StillTempUnschedulable(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	service := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := newZhipuCodingPlanAccount(12, 4, 4*time.Hour)

	runZhipu429(service, account, `{"error":{"message":"余额不足，请充值"}}`)

	require.Equal(t, 0, repo.rateLimitedCalls)
	require.Equal(t, 1, repo.tempCalls)
	require.Contains(t, repo.lastTempReason, cnBalanceLowReasonPrefix)
}

func TestCNProviderResponseIndicatesFrequencyLimit(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"zhipu frequency wording", zhipuFrequencyLimitedBody, true},
		{"generic too many requests", `{"error":{"message":"Too many requests, please slow down"}}`, true},
		{"kimi engine overloaded", kimiEngineOverloadedBody, true},
		{"openai style rate limit", `{"error":{"code":"rate_limit_exceeded","message":"Rate limit exceeded"}}`, true},
		{"quota wording wins", `{"error":{"message":"已达到速率限制，但本月额度已用尽"}}`, false},
		{"usage limit wording wins", `{"error":{"message":"You've reached your weekly usage limit"}}`, false},
		{"insufficient balance wins", `{"error":{"message":"insufficient balance"}}`, false},
		{"unrelated error", `{"error":{"message":"model not found"}}`, false},
		{"empty body", ``, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, cnProviderResponseIndicatesFrequencyLimit([]byte(tc.body)))
		})
	}
}

func TestCNProviderQuotaSnapshotNearExhausted(t *testing.T) {
	now := time.Now()
	require.False(t, cnProviderQuotaSnapshotNearExhausted(
		newZhipuCodingPlanAccount(12, 4, time.Hour), cnFrequencyLimitQuotaGuardPercent, now))
	require.True(t, cnProviderQuotaSnapshotNearExhausted(
		newZhipuCodingPlanAccount(90, 4, time.Hour), cnFrequencyLimitQuotaGuardPercent, now))
	require.True(t, cnProviderQuotaSnapshotNearExhausted(
		newZhipuCodingPlanAccount(12, 95, time.Hour), cnFrequencyLimitQuotaGuardPercent, now))

	// 快照缺失：无法证明与额度无关 → 保守视为接近耗尽（沿用窗口冷却）。
	require.True(t, cnProviderQuotaSnapshotNearExhausted(
		&Account{ID: 702, Platform: PlatformZhipu}, cnFrequencyLimitQuotaGuardPercent, now))
	require.True(t, cnProviderQuotaSnapshotNearExhausted(nil, cnFrequencyLimitQuotaGuardPercent, now))
}

func TestHandleUpstreamError_ZhipuFrequency429InvalidSnapshotKeepsWindowCooldown(t *testing.T) {
	for _, value := range []any{nil, "unknown", "NaN", "Inf", -1, true} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			repo := &rateLimitAccountRepoStub{}
			svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			account := newZhipuCodingPlanAccount(12, 4, 2*time.Hour)
			account.Extra[cnExtraKey(PlatformZhipu, cnExtraSuffixWeeklyUsed)] = value
			runZhipu429(svc, account, zhipuFrequencyLimitedBody)
			require.Equal(t, 1, repo.rateLimitedCalls)
			require.True(t, repo.lastRateLimitedAt.After(time.Now().Add(time.Hour)))
		})
	}
	t.Run("partial snapshot", func(t *testing.T) {
		repo := &rateLimitAccountRepoStub{}
		svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
		account := newZhipuCodingPlanAccount(12, 4, 2*time.Hour)
		delete(account.Extra, cnExtraKey(PlatformZhipu, cnExtraSuffixWeeklyUsed))
		runZhipu429(svc, account, zhipuFrequencyLimitedBody)
		require.Equal(t, 1, repo.rateLimitedCalls)
		require.True(t, repo.lastRateLimitedAt.After(time.Now().Add(time.Hour)))
	})
}

func newCNFrequency429SnapshotAccount(provider string, now time.Time) *Account {
	return &Account{
		ID:          703,
		Platform:    provider,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"account_mode": AccountModeCoding},
		Extra: map[string]any{
			cnExtraKey(provider, cnExtraSuffix5hUsed):       12.0,
			cnExtraKey(provider, cnExtraSuffix5hReset):      now.Add(2 * time.Hour),
			cnExtraKey(provider, cnExtraSuffixWeeklyUsed):   72.0,
			cnExtraKey(provider, cnExtraSuffixWeeklyReset):  now.Add(94 * time.Hour),
			cnExtraKey(provider, cnExtraSuffixMonthlyUsed):  20.0,
			cnExtraKey(provider, cnExtraSuffixMonthlyReset): now.Add(30 * 24 * time.Hour),
		},
	}
}

// 固定时钟验证每个窗口自己的重置边界；不修改进程级 time.Local。
func TestCNProviderQuotaSnapshotNearExhausted_WindowResetBoundary(t *testing.T) {
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	windows := []struct{ name, used, reset string }{
		{"5h", cnExtraSuffix5hUsed, cnExtraSuffix5hReset},
		{"weekly", cnExtraSuffixWeeklyUsed, cnExtraSuffixWeeklyReset},
		{"monthly", cnExtraSuffixMonthlyUsed, cnExtraSuffixMonthlyReset},
	}
	resets := []struct {
		name    string
		value   any
		expired bool
	}{
		{"future", now.Add(time.Second).Format(time.RFC3339), false},
		{"expired", now.Add(-time.Second).Format(time.RFC3339), true},
		{"exact reset", now.Format(time.RFC3339), true},
		{"missing", nil, false},
		{"invalid", "not-a-time", false},
		{"empty", "", false},
		{"zero timestamp", 0, false},
	}
	for _, provider := range []string{PlatformZhipu, PlatformKimi, PlatformMiniMax, PlatformDeepseek} {
		for _, window := range windows {
			if window.name == "monthly" && !cnQuotaHasMonthlyWindow(provider) {
				continue
			}
			for _, reset := range resets {
				for _, used := range []float64{89, 90, 99} {
					t.Run(fmt.Sprintf("%s/%s/%s/%.0f", provider, window.name, reset.name, used), func(t *testing.T) {
						account := newCNFrequency429SnapshotAccount(provider, now)
						account.Extra[cnExtraKey(provider, window.used)] = used
						if reset.value == nil {
							delete(account.Extra, cnExtraKey(provider, window.reset))
						} else {
							account.Extra[cnExtraKey(provider, window.reset)] = reset.value
						}
						want := used >= 90 && !reset.expired
						require.Equal(t, want, cnProviderQuotaSnapshotNearExhausted(account, cnFrequencyLimitQuotaGuardPercent, now))
					})
				}
			}
		}
	}
}

// 即使用量所属窗口已过期，缺失或无法解析的用量仍遵守原来的保守合同。
func TestCNProviderQuotaSnapshotNearExhausted_ExpiredWindowUnknownUsage(t *testing.T) {
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	for _, value := range []any{nil, "unknown", "NaN", "Inf", -1, true} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			account := newCNFrequency429SnapshotAccount(PlatformZhipu, now)
			account.Extra[cnExtraKey(PlatformZhipu, cnExtraSuffix5hReset)] = now.Add(-time.Minute)
			if value == nil {
				delete(account.Extra, cnExtraKey(PlatformZhipu, cnExtraSuffix5hUsed))
			} else {
				account.Extra[cnExtraKey(PlatformZhipu, cnExtraSuffix5hUsed)] = value
			}
			require.True(t, cnProviderQuotaSnapshotNearExhausted(account, cnFrequencyLimitQuotaGuardPercent, now))
		})
	}
}

// 通过真实的 HandleUpstreamError 入口检查持久冷却终点，而非仅断言 helper。
func TestHandleUpstreamError_CNFrequency429SnapshotExpiry(t *testing.T) {
	now := time.Now().UTC()
	past := now.Add(-time.Minute)
	cases := []struct {
		name      string
		provider  string
		extra     map[string]any
		body      string
		wantReset string // 为空时应使用默认秒级冷却。
	}{
		{"expired 5h with weekly headroom", PlatformZhipu, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: past,
		}, zhipuFrequencyLimitedBody, ""},
		{"exact 5h reset with weekly headroom", PlatformZhipu, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: now,
		}, zhipuFrequencyLimitedBody, ""},
		{"future 5h guard at threshold", PlatformZhipu, map[string]any{
			cnExtraSuffix5hUsed: 90.0,
		}, zhipuFrequencyLimitedBody, cnExtraSuffix5hReset},
		{"expired 5h with weekly guard", PlatformZhipu, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: past, cnExtraSuffixWeeklyUsed: 90.0,
		}, zhipuFrequencyLimitedBody, cnExtraSuffixWeeklyReset},
		{"expired weekly with 5h headroom", PlatformZhipu, map[string]any{
			cnExtraSuffixWeeklyUsed: 99.0, cnExtraSuffixWeeklyReset: past,
		}, zhipuFrequencyLimitedBody, ""},
		{"weekly guard keeps earliest future reset", PlatformZhipu, map[string]any{
			cnExtraSuffixWeeklyUsed: 90.0,
		}, zhipuFrequencyLimitedBody, cnExtraSuffix5hReset},
		{"missing high 5h reset stays conservative", PlatformZhipu, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: nil,
		}, zhipuFrequencyLimitedBody, cnExtraSuffixWeeklyReset},
		{"invalid high 5h reset stays conservative", PlatformZhipu, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: "invalid",
		}, zhipuFrequencyLimitedBody, cnExtraSuffixWeeklyReset},
		{"missing high weekly reset stays conservative", PlatformZhipu, map[string]any{
			cnExtraSuffixWeeklyUsed: 99.0, cnExtraSuffixWeeklyReset: nil,
		}, zhipuFrequencyLimitedBody, cnExtraSuffix5hReset},
		{"invalid high monthly reset stays conservative", PlatformKimi, map[string]any{
			cnExtraSuffixMonthlyUsed: 99.0, cnExtraSuffixMonthlyReset: "invalid",
		}, zhipuFrequencyLimitedBody, cnExtraSuffix5hReset},
		{"expired monthly with other window headroom", PlatformKimi, map[string]any{
			cnExtraSuffixMonthlyUsed: 99.0, cnExtraSuffixMonthlyReset: past,
		}, zhipuFrequencyLimitedBody, ""},
		{"expired 5h and weekly with valid monthly guard", PlatformKimi, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: past,
			cnExtraSuffixWeeklyUsed: 99.0, cnExtraSuffixWeeklyReset: past, cnExtraSuffixMonthlyUsed: 90.0,
		}, zhipuFrequencyLimitedBody, cnExtraSuffixMonthlyReset},
		{"minimax expired 5h", PlatformMiniMax, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: past,
		}, `{"error":{"message":"Too many requests"}}`, ""},
		{"deepseek future 5h guard", PlatformDeepseek, map[string]any{
			cnExtraSuffix5hUsed: 99.0,
		}, `{"error":{"message":"Too many requests"}}`, cnExtraSuffix5hReset},
		{"opencode keeps its quota cooldown", PlatformOpenCodeGo, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: past,
		}, zhipuFrequencyLimitedBody, cnExtraSuffixWeeklyReset},
		{"explicit quota still cools until weekly reset", PlatformZhipu, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: past,
		}, `{"error":{"message":"已达速率限制：本周额度已用尽"}}`, cnExtraSuffixWeeklyReset},
		{"unknown 429 still uses quota cooldown", PlatformZhipu, map[string]any{
			cnExtraSuffix5hUsed: 99.0, cnExtraSuffix5hReset: past,
		}, `{"error":{"message":"upstream rejected request"}}`, cnExtraSuffixWeeklyReset},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			account := newCNFrequency429SnapshotAccount(tc.provider, now)
			for suffix, value := range tc.extra {
				key := cnExtraKey(tc.provider, suffix)
				if value == nil {
					delete(account.Extra, key)
				} else {
					account.Extra[key] = value
				}
			}
			repo := &rateLimitAccountRepoStub{}
			svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			before := time.Now()
			runZhipu429(svc, account, tc.body)
			after := time.Now()

			require.Zero(t, repo.setErrorCalls)
			require.Zero(t, repo.tempCalls)
			require.Equal(t, 1, repo.rateLimitedCalls)
			require.Equal(t, account.ID, repo.lastRateLimitedID)
			if tc.wantReset != "" {
				reset := parseSchedulingResetAt(account.Extra[cnExtraKey(tc.provider, tc.wantReset)])
				require.NotNil(t, reset)
				require.True(t, reset.Equal(repo.lastRateLimitedAt), "must preserve the existing quota reset selection")
				return
			}
			cooldown := time.Duration(defaultRateLimit429CooldownSeconds) * time.Second
			require.False(t, repo.lastRateLimitedAt.Before(before.Add(cooldown)), "must apply the full default cooldown")
			require.False(t, repo.lastRateLimitedAt.After(after.Add(cooldown)), "expired usage must not extend cooldown to another window")
		})
	}
}
