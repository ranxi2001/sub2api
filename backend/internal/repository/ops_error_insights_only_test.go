package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsErrorInsightsOnlyUsesOneSharedAggregateQuery(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := NewOpsRepository(db)
	start := time.Date(2026, 12, 4, 9, 32, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)
	// The only allowed query is the shared report aggregation. An additional
	// count, raw-record fetch, or per-account lookup makes this test fail.
	mock.ExpectQuery(`(?s)^WITH dimensions AS .*e.created_at >= \$1 AND e.created_at < \$2.*LEFT JOIN accounts.*LEFT JOIN groups`).
		WithArgs(start, end).
		WillReturnRows(sqlmock.NewRows([]string{"dimension", "key", "label", "n", "detail"}).
			AddRow("types", "api_error", "api_error", 9, "").
			AddRow("accounts", "42", "North pool", 7, "").
			AddRow("accounts", "", "", 2, "").
			AddRow("groups", "7", "Primary group", 9, "").
			AddRow("models", "model-a", "model-a", 9, ""))
	result, err := repo.ListErrorLogs(context.Background(), &service.OpsErrorLogFilter{
		StartTime: &start, EndTime: &end, View: "all", UsageInsights: true, InsightsOnly: true,
	})
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	require.EqualValues(t, 9, result.Insights.Total)
	require.Equal(t, []service.OpsErrorInsightBucket{{Key: "42", Label: "North pool", Count: 7}, {Count: 2}}, result.Insights.Accounts)
	require.NoError(t, mock.ExpectationsWereMet())
}
