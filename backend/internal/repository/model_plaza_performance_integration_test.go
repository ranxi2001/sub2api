//go:build integration

package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPlazaPerformanceRollupPairsAndBounds(t *testing.T) {
	tx := testTx(t)
	_, err := tx.ExecContext(t.Context(), `CREATE TEMP TABLE channel_monitor_v2_metrics_rollup
        (LIKE public.channel_monitor_v2_metrics_rollup INCLUDING DEFAULTS) ON COMMIT DROP`)
	require.NoError(t, err)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err = tx.ExecContext(t.Context(), `
        INSERT INTO channel_monitor_v2_metrics_rollup
         (bucket_start, bucket_seconds, group_id, platform, model, success_requests, error_requests, ttft_sum_ms, ttft_count)
        VALUES
         ($1::timestamptz, 3600, 10, 'openai', 'a', 2, 3, 100, 1),
         ($1, 3600, 10, 'anthropic', 'b', 4, 1, 600, 3),
         ($1, 3600, 10, 'openai', 'b', 100, 0, 0, 0),
         ($1, 3600, 10, 'anthropic', 'a', 100, 0, 0, 0),
         ($1, 3600, 10, 'openai', '__other__', 100, 0, 0, 0),
         ($1, 3600, 20, 'openai', 'a', 100, 0, 0, 0),
         ($1, 300, 10, 'openai', 'a', 100, 0, 0, 0),
         ($1 - interval '1 hour', 3600, 10, 'openai', 'a', 100, 0, 0, 0),
         ($1 + interval '23 hours', 3600, 10, 'openai', 'a', 0, 1, 0, 0),
         ($1 + interval '24 hours', 3600, 10, 'openai', 'a', 100, 0, 0, 0)`, start)
	require.NoError(t, err)
	repo := &modelPlazaPerformanceRepository{db: tx}
	got, err := repo.Hourly(t.Context(), 10, start, []service.PlazaPerformanceModel{
		{Platform: "openai", Model: "a"}, {Platform: "anthropic", Model: "b"},
		{Platform: "openai", Model: service.ChannelMonitorV2OtherModel},
	})
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, start, got[0].Start.UTC())
	require.Equal(t, int64(6), got[0].Success)
	require.Equal(t, int64(4), got[0].Errors)
	require.Equal(t, int64(700), got[0].TTFTSum)
	require.Equal(t, int64(4), got[0].TTFTCount)
	require.Equal(t, start.Add(23*time.Hour), got[1].Start.UTC())
	require.Equal(t, int64(1), got[1].Errors)

	totals, err := repo.Totals(t.Context(), start)
	require.NoError(t, err)
	key := func(group int64, platform, model string) service.PlazaPerformanceKey {
		return service.PlazaPerformanceKey{GroupID: group, PlazaPerformanceModel: service.PlazaPerformanceModel{Platform: platform, Model: model}}
	}
	require.Len(t, totals, 5)
	a := totals[key(10, "openai", "a")]
	require.Equal(t, []int64{2, 4, 100, 1}, []int64{a.Success, a.Errors, a.TTFTSum, a.TTFTCount})
	require.Equal(t, int64(100), totals[key(20, "openai", "a")].Success)
	require.NotContains(t, totals, key(10, "openai", service.ChannelMonitorV2OtherModel))
}
