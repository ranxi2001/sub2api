package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type modelPlazaPerformanceRepository struct{ db sqlQueryer }

func NewModelPlazaPerformanceRepository(db *sql.DB) service.ModelPlazaPerformanceRepository {
	return &modelPlazaPerformanceRepository{db: db}
}

func (r *modelPlazaPerformanceRepository) V2Enabled(ctx context.Context) (bool, error) {
	var enabled bool
	err := scanSingleRow(ctx, r.db, "SELECT enabled FROM channel_monitor_v2_config WHERE id = 1", nil, &enabled)
	return enabled, err
}

// Check coverage before folding multiple models or hours into one row.
// Incomplete buckets still supply success and latency, but no output rate.
const plazaOutputTokensSQL = `CASE WHEN BOOL_AND(
    duration_count = success_requests AND
    ((success_requests = 0 AND duration_sum_ms = 0 AND output_tokens = 0) OR
     (success_requests > 0 AND duration_sum_ms > 0 AND output_tokens > 0))
) THEN SUM(output_tokens) ELSE 0 END AS output_tokens`

// Passive hourly rollups store the request model. Match zipped pairs, not two
// independent IN lists: a composite group can have different models per platform.
const plazaPerformanceSQL = `
SELECT m.bucket_start, SUM(m.success_requests), SUM(m.error_requests),
       SUM(m.ttft_sum_ms), SUM(m.ttft_count), SUM(m.duration_sum_ms), SUM(m.duration_count),
       ` + plazaOutputTokensSQL + `
FROM channel_monitor_v2_metrics_rollup m
JOIN unnest($4::text[], $5::text[]) AS visible(platform, model)
  ON m.platform = visible.platform AND m.model = visible.model
WHERE m.bucket_seconds = 3600 AND m.group_id = $1
  AND m.bucket_start >= $2 AND m.bucket_start < $3
  AND m.model <> '__other__' AND (m.success_requests > 0 OR m.error_requests > 0)
GROUP BY m.bucket_start ORDER BY m.bucket_start`

// One range of the primary key: 24 hourly buckets of all groups.
const plazaPerformanceTotalsSQL = `
SELECT group_id, platform, model, SUM(success_requests), SUM(error_requests),
       SUM(ttft_sum_ms), SUM(ttft_count), SUM(duration_sum_ms), SUM(duration_count),
       ` + plazaOutputTokensSQL + `
FROM channel_monitor_v2_metrics_rollup
WHERE bucket_seconds = 3600 AND bucket_start >= $1 AND bucket_start < $2
  AND group_id > 0 AND model <> '__other__'
GROUP BY group_id, platform, model
HAVING SUM(success_requests) + SUM(error_requests) > 0`

func (r *modelPlazaPerformanceRepository) Totals(ctx context.Context, start time.Time) (map[service.PlazaPerformanceKey]service.PlazaPerformanceHour, error) {
	rows, err := r.db.QueryContext(ctx, plazaPerformanceTotalsSQL, start, start.Add(service.PlazaPerformanceHours*time.Hour))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	totals := make(map[service.PlazaPerformanceKey]service.PlazaPerformanceHour)
	for rows.Next() {
		var key service.PlazaPerformanceKey
		h := service.PlazaPerformanceHour{Start: start}
		if err := rows.Scan(&key.GroupID, &key.Platform, &key.Model, &h.Success, &h.Errors, &h.TTFTSum, &h.TTFTCount, &h.DurationSum, &h.DurationCount, &h.OutputTokens); err != nil {
			return nil, err
		}
		totals[key] = h
	}
	return totals, rows.Err()
}

func (r *modelPlazaPerformanceRepository) Hourly(ctx context.Context, groupID int64, start time.Time, models []service.PlazaPerformanceModel) ([]service.PlazaPerformanceHour, error) {
	if groupID <= 0 || len(models) == 0 {
		return nil, nil
	}
	platforms, names := make([]string, len(models)), make([]string, len(models))
	for i, m := range models {
		platforms[i], names[i] = m.Platform, m.Model
	}
	rows, err := r.db.QueryContext(ctx, plazaPerformanceSQL, groupID, start, start.Add(service.PlazaPerformanceHours*time.Hour), pq.Array(platforms), pq.Array(names))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	hours := make([]service.PlazaPerformanceHour, 0, service.PlazaPerformanceHours)
	for rows.Next() {
		var h service.PlazaPerformanceHour
		if err := rows.Scan(&h.Start, &h.Success, &h.Errors, &h.TTFTSum, &h.TTFTCount, &h.DurationSum, &h.DurationCount, &h.OutputTokens); err != nil {
			return nil, err
		}
		hours = append(hours, h)
	}
	return hours, rows.Err()
}
