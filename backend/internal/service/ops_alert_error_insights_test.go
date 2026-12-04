//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type opsAlertInsightsRepo struct {
	OpsRepository
	list func(context.Context, *OpsErrorLogFilter) (*OpsErrorLogList, error)
}

func (r *opsAlertInsightsRepo) ListErrorLogs(ctx context.Context, f *OpsErrorLogFilter) (*OpsErrorLogList, error) {
	return r.list(ctx, f)
}

func TestOpsAlertErrorInsightsReuseSnapshotAndSettings(t *testing.T) {
	start := time.Date(2026, 12, 4, 18, 32, 0, 0, time.FixedZone("KST", 9*3600))
	window := OpsDashboardFilter{StartTime: start, EndTime: start.Add(5 * time.Minute), Platform: "openai"}
	groupID := int64(7)
	window.GroupID = &groupID
	snapshot := &OpsErrorInsights{Total: 100, BalanceMode: "collapse", Accounts: []OpsErrorInsightBucket{
		{Key: "42", Label: "North pool", Count: 80},
		{Key: "", Count: 15},
		{Key: "__other__", Count: 5},
	}}
	calls := 0
	repo := &opsAlertInsightsRepo{list: func(ctx context.Context, f *OpsErrorLogFilter) (*OpsErrorLogList, error) {
		calls++
		require.True(t, f.UsageInsights)
		require.True(t, f.InsightsOnly, "mail must not fetch raw records or repeat pagination counts")
		require.Equal(t, "collapse", f.BalanceMode, "same setting resolution as the report")
		require.Equal(t, "all", f.View)
		require.Equal(t, "openai", f.Platform)
		require.Equal(t, &groupID, f.GroupID)
		require.Equal(t, start.UTC(), *f.StartTime)
		require.Equal(t, start.Add(5*time.Minute).UTC(), *f.EndTime)
		require.False(t, f.IncludeRecoveredUpstream, "do not turn a recovered attempt into a request error")
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 2*time.Second)
		return &OpsErrorLogList{Insights: snapshot}, nil
	}}
	svc := &OpsService{opsRepo: repo, settingRepo: &errorInsightsSettingsRepo{value: "collapse"}}
	load := newOpsAlertErrorInsightsLoader(t.Context(), svc, window)
	for _, locale := range []string{"en", "zh", "en"} {
		got := load()
		require.Same(t, snapshot, got)
		body := opsAlertErrorInsightsHTML(got, window, locale)
		require.Contains(t, body, "[2026-12-04T09:32:00Z, 2026-12-04T09:37:00Z) UTC")
		require.Contains(t, body, "North pool (#42)")
		for _, bucket := range snapshot.Accounts {
			require.Contains(t, body, fmt.Sprintf("<td>%d</td><td>%.1f%%</td>", bucket.Count, 100*float64(bucket.Count)/float64(snapshot.Total)))
		}
		// A saved template without the placeholder must still receive the block.
		preview, err := renderNotificationEmail(NotificationEmailEventOpsAlert, "Operations alert", "<body><p>Original alert</p></body>", nil, map[string]string{"platform_summary": body})
		require.NoError(t, err)
		require.Contains(t, preview.HTML, "Original alert")
		require.Contains(t, preview.HTML, body)
		if locale == "en" {
			require.Contains(t, body, "NOT request failure rates")
			require.Contains(t, body, "Historical supplier attribution is unknown")
			require.Contains(t, body, "Other accounts (outside Top 10)")
			require.Contains(t, body, "Unassigned account")
		} else {
			require.Contains(t, body, "不是请求失败率")
			require.Contains(t, body, "历史供应商归属未知")
		}
	}
	require.Equal(t, 1, calls, "one report snapshot across recipients and languages")
}

func TestOpsAlertErrorInsightsUnavailableDoesNotClaimHealthy(t *testing.T) {
	window := OpsDashboardFilter{StartTime: time.Unix(1, 0), EndTime: time.Unix(61, 0)}
	for _, queryErr := range []error{context.DeadlineExceeded, errors.New("synthetic repository failure"), nil} {
		calls := 0
		svc := &OpsService{opsRepo: &opsAlertInsightsRepo{list: func(context.Context, *OpsErrorLogFilter) (*OpsErrorLogList, error) {
			calls++
			return nil, queryErr
		}}}
		load := newOpsAlertErrorInsightsLoader(t.Context(), svc, window)
		require.Nil(t, load())
		require.Nil(t, load())
		require.Equal(t, 1, calls)
		body := opsAlertErrorInsightsHTML(load(), window, "en")
		require.Contains(t, body, "unavailable")
		require.NotContains(t, body, "0.0%")
		require.NotContains(t, body, "synthetic repository failure")
		preview, err := renderNotificationEmail(NotificationEmailEventOpsAlert, "Operations alert", "<p>Original platform alert</p>", nil, map[string]string{"platform_summary": body})
		require.NoError(t, err)
		require.Contains(t, preview.HTML, "Original platform alert")
		require.Contains(t, preview.HTML, "unavailable")
	}
	for _, locale := range []string{"en", "zh"} {
		body := opsAlertErrorInsightsHTML(&OpsErrorInsights{}, window, locale)
		require.NotContains(t, body, "0.0%")
		if locale == "en" {
			require.Contains(t, body, "does not establish account health")
		}
	}
	// Reject scopes the report cannot express before touching any repository.
	window.OpenAIOAuthOnly = true
	require.Nil(t, newOpsAlertErrorInsightsLoader(t.Context(), &OpsService{}, window)())
}

func TestOpsAlertErrorInsightsNamesAreSafeAndQualified(t *testing.T) {
	window := OpsDashboardFilter{StartTime: time.Unix(1, 0), EndTime: time.Unix(61, 0)}
	label := `<img src=x> fixture@example.invalid 192.0.2.8 2001:db8::1 sk-synthetic12345678901234567890 token=short ` + strings.Repeat("名", 100)
	data := &OpsErrorInsights{Total: 3, Accounts: []OpsErrorInsightBucket{
		{Key: "1", Label: label, Count: 1},
		{Key: "2", Label: "2", Count: 1},
		{Key: "3", Count: 1},
	}}
	body := opsAlertErrorInsightsHTML(data, window, "en")
	for _, secret := range []string{"<img", "fixture@example.invalid", "192.0.2.8", "2001:db8::1", "sk-synthetic12345678901234567890", "token=short", strings.Repeat("名", 81)} {
		require.NotContains(t, body, secret)
	}
	require.Contains(t, body, "&lt;img")
	require.Contains(t, body, "Account name unavailable (#2)")
	require.Contains(t, body, "Account name unavailable (#3)")
	require.Equal(t, label, data.Accounts[0].Label, "rendering must not mutate the shared chart snapshot")
}

func TestOpsErrorInsightsRequiresFixedWindowAndMonitoring(t *testing.T) {
	svc := &OpsService{}
	_, err := svc.GetErrorInsights(t.Context(), OpsErrorLogFilter{})
	require.Error(t, err)
	start, end := time.Unix(1, 0), time.Unix(61, 0)
	_, err = svc.GetErrorInsights(t.Context(), OpsErrorLogFilter{StartTime: &start, EndTime: &start})
	require.Error(t, err)
	_, err = svc.GetErrorInsights(t.Context(), OpsErrorLogFilter{StartTime: &end, EndTime: &start})
	require.Error(t, err)
	_, err = svc.GetErrorInsights(t.Context(), OpsErrorLogFilter{StartTime: &start, EndTime: &end})
	require.ErrorContains(t, err, "unavailable")
	svc.SetMonitoringEnabled(false)
	_, err = svc.GetErrorInsights(t.Context(), OpsErrorLogFilter{StartTime: &start, EndTime: &end})
	require.ErrorIs(t, err, ErrOpsDisabled)
}
