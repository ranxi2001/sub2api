package repository

import (
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestPlazaPerformanceReadsOneBoundedPassiveRollup(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := NewModelPlazaPerformanceRepository(db)
	mock.ExpectQuery("SELECT enabled FROM channel_monitor_v2_config WHERE id = 1").
		WillReturnRows(sqlmock.NewRows([]string{"enabled"}).AddRow(true))
	enabled, err := repo.V2Enabled(t.Context())
	require.NoError(t, err)
	require.True(t, enabled)
	start := time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC)
	empty, err := repo.Hourly(t.Context(), 7, start, nil)
	require.NoError(t, err)
	require.Empty(t, empty)
	require.Contains(t, plazaPerformanceSQL, "FROM channel_monitor_v2_metrics_rollup")
	require.Contains(t, plazaPerformanceSQL, "m.bucket_seconds = 3600 AND m.group_id = $1")
	require.Contains(t, plazaPerformanceSQL, "m.bucket_start >= $2 AND m.bucket_start < $3")
	require.Contains(t, plazaPerformanceSQL, "m.platform = visible.platform AND m.model = visible.model")
	require.Contains(t, plazaPerformanceSQL, "m.model <> '__other__'")
	mock.ExpectQuery(regexp.QuoteMeta(plazaPerformanceSQL)).
		WithArgs(int64(7), start, start.Add(24*time.Hour), pq.Array([]string{"openai", "anthropic"}), pq.Array([]string{"a", "b"})).
		WillReturnRows(sqlmock.NewRows([]string{"bucket_start", "success_requests", "error_requests", "ttft_sum_ms", "ttft_count", "duration_sum_ms", "duration_count", "output_tokens"}).
			AddRow(start, 5, 2, 900, 3, 3000, 5, 120)).RowsWillBeClosed()
	got, err := repo.Hourly(t.Context(), 7, start, []service.PlazaPerformanceModel{{Platform: "openai", Model: "a"}, {Platform: "anthropic", Model: "b"}})
	require.NoError(t, err)
	require.Equal(t, []service.PlazaPerformanceHour{{Start: start, Success: 5, Errors: 2, TTFTSum: 900, TTFTCount: 3, DurationSum: 3000, DurationCount: 5, OutputTokens: 120}}, got)
	mock.ExpectQuery(regexp.QuoteMeta(plazaPerformanceTotalsSQL)).
		WithArgs(start, start.Add(24*time.Hour)).
		WillReturnRows(sqlmock.NewRows([]string{"group_id", "platform", "model", "success_requests", "error_requests", "ttft_sum_ms", "ttft_count", "duration_sum_ms", "duration_count", "output_tokens"}).
			AddRow(7, "openai", "a", 10, 2, 900, 3, 4000, 10, 200)).RowsWillBeClosed()
	totals, err := repo.Totals(t.Context(), start)
	require.NoError(t, err)
	key := service.PlazaPerformanceKey{GroupID: 7, PlazaPerformanceModel: service.PlazaPerformanceModel{Platform: "openai", Model: "a"}}
	require.Equal(t, 50.0, *totals[key].Summary().OutputTokensPerSecond)
	require.NoError(t, mock.ExpectationsWereMet())
}
