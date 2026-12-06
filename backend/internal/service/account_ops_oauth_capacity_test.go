package service

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func opsCapacityFixture(id int64, used float64, now time.Time) Account {
	return Account{ID: id, Name: "OAuth fixture", Type: AccountTypeOAuth, Platform: PlatformOpenAI,
		Status: StatusActive, Schedulable: true, Concurrency: 10, GroupIDs: []int64{1},
		Groups: []*Group{{ID: 1, Name: "Codex fixture group"}},
		Extra: map[string]any{
			"codex_7d_used_percent": used, "codex_7d_window_minutes": 10080,
			"codex_usage_updated_at": now.Add(-time.Minute).Format(time.RFC3339Nano),
			"codex_7d_reset_at":      now.Add(30 * time.Minute).Format(time.RFC3339Nano),
		},
	}
}

type opsCapacityRepo struct {
	AccountRepository
	accounts []Account
	err      error
	calls    int
}

func (r *opsCapacityRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			return &r.accounts[i], nil
		}
	}
	return nil, ErrAccountNotFound
}

func (r *opsCapacityRepo) ListAllWithFilters(ctx context.Context, _, _, _, _ string, _ int64, _ string) ([]Account, error) {
	r.calls++
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("capacity query must have a deadline")
	}
	return r.accounts, r.err
}

func TestOAuthCapacityCountsDistributionAndScope(t *testing.T) {
	now := time.Now()
	accounts := []Account{
		opsCapacityFixture(1, 100, now), opsCapacityFixture(2, 90, now),
		opsCapacityFixture(3, 20, now), opsCapacityFixture(4, 40, now),
		opsCapacityFixture(5, 0, now), opsCapacityFixture(6, 0, now),
		opsCapacityFixture(7, 0, now), opsCapacityFixture(8, 0, now),
	}
	accounts[3].Schedulable = false
	accounts[4].Extra["codex_usage_updated_at"] = now.Add(-time.Hour).Format(time.RFC3339Nano)
	accounts[5].Type = AccountTypeAPIKey
	accounts[6].QuotaDimension = QuotaDimensionSpark
	accounts[7].Platform = PlatformAnthropic
	accounts = append(accounts, accounts[2]) // Duplicate rows never double-count.
	repo := &opsCapacityRepo{accounts: accounts}
	svc := NewAccountOpsService(nil, nil, nil)
	svc.accounts = repo
	result := svc.loadOAuthCapacity(context.Background(), &AccountOpsEvent{AccountID: 1, Kind: "weekly_quota"})
	require.Empty(t, result.Unavailable)
	s := result.Stats
	require.Equal(t, 5, s.Total)
	require.Equal(t, 2, s.Available)
	require.Equal(t, 1, s.Blocked)
	require.Equal(t, 1, s.Unknown)
	require.Equal(t, 1, s.Exhausted)
	require.Equal(t, 1, s.Low)
	require.Equal(t, 37.5, s.Mean) // (0 + 10 + 80 + 60) / 4
	require.Equal(t, 35.0, s.Median)
	require.Equal(t, 1, s.ResetHour)
	require.Equal(t, 1, s.ResetDay)
	require.Len(t, result.Groups, 1)
	require.Equal(t, s, result.Groups[0].Stats)
	require.Equal(t, 1, repo.calls)
}

func TestOAuthCapacityWeeklyEvidenceValidity(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		mutate func(*Account)
		known  bool
	}{
		{"valid", func(*Account) {}, true},
		{"missing", func(a *Account) { delete(a.Extra, "codex_7d_used_percent") }, false},
		{"wrong window", func(a *Account) { a.Extra["codex_7d_window_minutes"] = 300 }, false},
		{"stale", func(a *Account) {
			a.Extra["codex_usage_updated_at"] = now.Add(-16 * time.Minute).Format(time.RFC3339Nano)
		}, false},
		{"future", func(a *Account) { a.Extra["codex_usage_updated_at"] = now.Add(time.Minute).Format(time.RFC3339Nano) }, false},
		{"reset elapsed", func(a *Account) { a.Extra["codex_7d_reset_at"] = now.Add(-time.Second).Format(time.RFC3339Nano) }, false},
		{"unknown reset", func(a *Account) { delete(a.Extra, "codex_7d_reset_at") }, true},
		{"nan", func(a *Account) { a.Extra["codex_7d_used_percent"] = math.NaN() }, false},
		{"infinite", func(a *Account) { a.Extra["codex_7d_used_percent"] = math.Inf(1) }, false},
		{"negative", func(a *Account) { a.Extra["codex_7d_used_percent"] = -1.0 }, false},
		{"identity conflict", func(a *Account) {
			a.Credentials = map[string]any{"email": "first@example.test"}
			a.Extra["email"] = "second@example.test"
		}, false},
		{"fresh unrelated update", func(a *Account) {
			stamp := strconv.FormatInt(now.Add(-time.Hour).UnixNano(), 10)
			a.Extra[CodexUsageFieldVersionsKey] = map[string]any{"codex_7d_used_percent": stamp, "codex_7d_window_minutes": stamp}
		}, false},
		{"atomic evidence", func(a *Account) {
			a.Extra["codex_7d_window_minutes"] = 300
			a.Extra[openAI429WeeklyEvidenceKey] = openAI429WeeklyEvidence(80, now.Add(-time.Minute), nil)
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := opsCapacityFixture(1, 80, now)
			tc.mutate(&a)
			w := opsCodexCapacityWindow(&a, now)
			require.Equal(t, tc.known, w.Status == "ok")
		})
	}
}

func TestOAuthCapacityAvailabilityAndLatestFailure(t *testing.T) {
	now := time.Now()
	svc := NewAccountOpsService(nil, nil, nil)
	e := &AccountOpsEvent{AccountID: 1, Kind: "weekly_quota", Signal: "codex_weekly_header", LastSeen: now}
	a := opsCapacityFixture(1, 20, now)
	item := svc.oauthCapacityAccount(context.Background(), &a, e, now)
	require.Equal(t, 0.0, *item.Remaining)
	require.False(t, item.Available)
	e.LastSeen = now.Add(-2 * time.Minute)
	item = svc.oauthCapacityAccount(context.Background(), &a, e, now)
	require.Equal(t, 80.0, *item.Remaining, "newer evidence wins over an older queued alert")
	require.True(t, item.Available)
	for _, mutate := range []func(*Account){
		func(a *Account) { a.Status = "error" },
		func(a *Account) { a.Schedulable = false },
		func(a *Account) { a.PerformancePaused = true },
		func(a *Account) { a.Concurrency = 0 },
		func(a *Account) { until := now.Add(time.Hour); a.RateLimitResetAt = &until },
		func(a *Account) { until := now.Add(time.Hour); a.TempUnschedulableUntil = &until },
		func(a *Account) { a.Extra[OAuthInitialProxyRequiredExtraKey] = true },
		func(a *Account) {
			a.Extra["codex_5h_used_percent"] = 100.0
			a.Extra["codex_5h_reset_at"] = now.Add(time.Hour).Format(time.RFC3339Nano)
		},
	} {
		a = opsCapacityFixture(1, 20, now)
		mutate(&a)
		item = svc.oauthCapacityAccount(context.Background(), &a, e, now)
		require.False(t, item.Available)
		require.Equal(t, 80.0, *item.Remaining)
	}
}

func TestOAuthCapacityUnknownAndRecoveryCounts(t *testing.T) {
	now := time.Now()
	zero, twenty, full := 0.0, 20.0, 100.0
	hour, day, later := now.Add(time.Hour), now.Add(24*time.Hour), now.Add(25*time.Hour)
	s := summarizeOAuthCapacity([]opsOAuthCapacityAccount{
		{Remaining: &zero, Reset: &hour}, {Remaining: &zero, Reset: &day},
		{Remaining: &zero, Reset: &later}, {Remaining: &zero},
		{Remaining: &twenty, Available: true}, {Remaining: &full, Available: true}, {},
	}, now)
	require.Equal(t, 1, s.ResetHour)
	require.Equal(t, 2, s.ResetDay)
	require.Equal(t, 1, s.ResetUnknown)
	require.Equal(t, &hour, s.NextReset)
	require.Equal(t, 20.0, s.Mean)
	require.Equal(t, 0.0, s.Median)
	require.Equal(t, 1, s.Low)
	require.Contains(t, opsCapacityPercentiles(opsOAuthCapacityStats{Total: 2, Unknown: 2}), "未知")
	require.Contains(t, opsCapacityCoverage(opsOAuthCapacityStats{}), "不适用")
	odd := summarizeOAuthCapacity([]opsOAuthCapacityAccount{{Remaining: &full}, {Remaining: &zero}, {Remaining: &twenty}}, now)
	require.Equal(t, 20.0, odd.Median)
	require.Equal(t, 40.0, odd.Mean)
}

func TestOAuthCapacityAnthropicAndShadowState(t *testing.T) {
	now := time.Now()
	svc := NewAccountOpsService(nil, nil, nil)
	a := opsCapacityFixture(1, 20, now)
	a.Platform = PlatformAnthropic
	a.Extra = map[string]any{
		"passive_usage_sampled_at":     now.Add(-time.Minute).Format(time.RFC3339Nano),
		"passive_usage_7d_utilization": 0.75,
		"passive_usage_7d_reset":       now.Add(time.Hour).Format(time.RFC3339Nano),
		"session_window_utilization":   1.0,
	}
	end := now.Add(time.Hour)
	a.SessionWindowEnd = &end
	item := svc.oauthCapacityAccount(context.Background(), &a, &AccountOpsEvent{}, now)
	require.Equal(t, 25.0, *item.Remaining)
	require.False(t, item.Available, "short window exhaustion must block weekly reserve")

	parent, shadow := opsCapacityFixture(1, 100, now), opsCapacityFixture(2, 20, now)
	shadow.ParentAccountID = &parent.ID
	shadow.QuotaDimension = QuotaDimensionSpark
	svc.accounts = &opsCapacityRepo{accounts: []Account{parent, shadow}}
	event := &AccountOpsEvent{AccountID: shadow.ID, Kind: "weekly_quota"}
	pool := svc.loadOAuthCapacity(context.Background(), event)
	require.Equal(t, 1, pool.Stats.Total, "parent/global quota is not Spark capacity")
	require.Equal(t, 1, pool.Stats.Available, "parent weekly exhaustion alone does not block Spark")
	parent.Status = "error"
	svc.accounts = &opsCapacityRepo{accounts: []Account{parent, shadow}}
	pool = svc.loadOAuthCapacity(context.Background(), event)
	require.Equal(t, 0, pool.Stats.Available)
	require.Equal(t, 1, pool.Stats.Blocked)
}

func TestOAuthCapacityLookupFailureDoesNotDropEmail(t *testing.T) {
	now := time.Now()
	repo := &opsCapacityRepo{accounts: []Account{opsCapacityFixture(1, 50, now)}, err: errors.New("private connection details")}
	sender := &accountOpsSenderStub{}
	settings := &accountOpsSettingsStub{}
	svc := NewAccountOpsService(settings, &accountOpsRepoStub{}, sender)
	svc.accounts = repo
	cfg := defaultAccountOpsConfig()
	cfg.Enabled, cfg.Recipient = true, "ops@example.test"
	require.NoError(t, svc.SaveConfig(context.Background(), cfg))
	e := &AccountOpsEvent{AccountID: 1, AccountName: "fixture", Kind: "weekly_quota", HTTPStatus: 429, LastSeen: now}
	svc.deliverNotification(context.Background(), e)
	require.Equal(t, 1, sender.calls)
	require.Contains(t, sender.body, "统计暂不可用")
	require.Contains(t, sender.body, "HTTP 429")
	require.NotContains(t, sender.body, "private connection details")
	require.NotContains(t, sender.body, "0 / 0")
	require.Nil(t, svc.loadOAuthCapacity(context.Background(), &AccountOpsEvent{Kind: "balance_low"}))
}

func TestOAuthCapacityEmailRendering(t *testing.T) {
	now := time.Date(2026, 12, 7, 2, 24, 39, 0, time.FixedZone("KST", 9*3600))
	svc := NewAccountOpsService(nil, nil, nil)
	svc.timezone = now.Location()
	oldest, reset := now.Add(-5*time.Minute), now.Add(35*time.Minute)
	capacity := &accountOpsOAuthCapacity{Scope: "本站 · openai OAuth · global 周额度", At: now,
		Stats: opsOAuthCapacityStats{Total: 20, Available: 8, Blocked: 3, Unknown: 2, Exhausted: 7, Low: 5,
			Mean: 24.6, Median: 12.5, ResetHour: 2, ResetDay: 6, ResetUnknown: 1, Oldest: &oldest, NextReset: &reset},
		Groups: []opsOAuthCapacityGroup{{Name: "Codex <fixture>", Stats: opsOAuthCapacityStats{Total: 10, Available: 4, Unknown: 2, Mean: 20, Median: 10}}},
	}
	e := &AccountOpsEvent{AccountID: 101, AccountName: "Example OAuth <A>", Kind: "weekly_quota", Signal: "codex_weekly_header", HTTPStatus: 429, LastSeen: now, Occurrences: 2}
	message := svc.notificationMessage(e, capacity)
	require.Contains(t, message.title, "OAuth 可用 8/20")
	for _, want := range []string{"24.6% / 12.5%", "覆盖率 90.0%", "1 小时内 2 个", "24 小时内 6 个", "2026-12-07 02:24:39 KST", "Codex &lt;fixture&gt;", "Example OAuth &lt;A&gt;", "HTTP 429"} {
		require.Contains(t, message.html, want)
	}
	require.NotContains(t, message.html, "Codex <fixture>")
	require.NotContains(t, message.plain, "覆盖率", "robot message contract remains unchanged")
	// The normal CI artifact already collects this directory. The fixture is
	// rendered by the real mail renderer and never delivered through SMTP.
	if dir := os.Getenv("RUNNER_TEMP"); dir != "" {
		dir = filepath.Join(dir, "go-test-results")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "oauth-weekly-email.html"), []byte("<!doctype html><html lang=\"zh-CN\"><meta charset=\"utf-8\"><title>OAuth weekly email fixture</title><body>"+message.html+"</body></html>"), 0o644))
	}
}
