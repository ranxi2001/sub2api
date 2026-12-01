//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestErrorRequestInsightsHideCollapseAndPagination(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	start := time.Date(2002, 6, 8, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE request_id LIKE 'error-insights-%'")
	})
	insert := func(i int, owner, source, phase, message, model string, upstream *int) {
		_, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{RequestID: fmt.Sprintf("error-insights-%d", i),
			CreatedAt: start.Add(time.Duration(i) * time.Minute), Platform: "openai", ErrorPhase: phase, ErrorType: "billing_error",
			ErrorOwner: owner, ErrorSource: source, StatusCode: 403, UpstreamStatusCode: upstream, ErrorMessage: message, Model: model, Severity: "P3"})
		require.NoError(t, err)
	}
	insert(1, "client", "client_request", "request", service.InsufficientUserBalanceMessage, "model-a", nil)
	insert(2, "client", "client_request", "request", "Insufficient user balance", "model-b", nil)
	upstream := 403
	insert(3, "provider", "upstream_http", "upstream", "Insufficient user balance", "model-a", &upstream)
	insert(4, "client", "client_request", "auth", "Invalid API key", "model-c", nil)
	insert(5, "", "", "request", "Insufficient user balance", "model-c", nil)
	filter := &service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, View: "all", UsageInsights: true, BalanceMode: "hide", Page: 1, PageSize: 1}
	out, err := repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, 3, out.Total, "upstream balance, other 403 and unknown source must remain visible")
	require.EqualValues(t, 3, out.Insights.Total, "aggregate must not count just the page")
	require.Len(t, out.Errors, 1)
	require.Len(t, out.Insights.Accounts, 1)
	require.Empty(t, out.Insights.Accounts[0].Key)
	filter.BalanceMode = "collapse"
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, 4, out.Total)
	require.EqualValues(t, 5, out.Insights.Total, "collapse must retain actual chart count")
	filter.Page = 4
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Len(t, out.Errors, 1)
	require.Equal(t, "error-insights-2", out.Errors[0].RequestID)
	require.EqualValues(t, 2, out.Errors[0].CollapsedCount)
	filter.Model = "model-a"
	filter.Page = 1
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, 2, out.Total)
	require.EqualValues(t, 2, out.Insights.Total)
	filter.BalanceMode = ""
	filter.Model = ""
	filter.StatusCodes = []int{403}
	filter.PageSize = 20
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, 5, out.Total)
	for _, row := range out.Errors {
		require.Zero(t, row.CollapsedCount)
	}
	filter.EndTime = &start
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Zero(t, out.Total)
	require.Zero(t, out.Insights.Total)
}

func TestErrorRequestInsightsLongTail(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	start := time.Date(2002, 6, 9, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE request_id LIKE 'error-insights-tail-%'")
	})
	for i := 0; i < 14; i++ {
		_, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{RequestID: fmt.Sprintf("error-insights-tail-%d", i), CreatedAt: start, Platform: "openai", ErrorPhase: "upstream", ErrorType: "api_error", ErrorOwner: "provider", ErrorSource: "upstream_http", StatusCode: 502, Model: fmt.Sprintf("model-%02d", i), Severity: "P3"})
		require.NoError(t, err)
	}
	out, err := repo.ListErrorLogs(ctx, &service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, View: "all", UsageInsights: true})
	require.NoError(t, err)
	require.EqualValues(t, 14, out.Insights.Total)
	require.Len(t, out.Insights.Models, 11)
	var count int64
	for _, b := range out.Insights.Models {
		count += b.Count
		if b.Key == "__other__" {
			require.EqualValues(t, 4, b.Count)
		}
	}
	require.EqualValues(t, 14, count)
}
