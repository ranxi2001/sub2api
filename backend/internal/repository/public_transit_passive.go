package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// GetPublicTransitPassiveAggregates returns privacy-safe request aggregates
// from existing V2/V3 rollups. It intentionally
// returns no user/account/key/channel identifiers; group IDs are used only to
// join the public group name and are discarded by the service DTO layer.
func (r *opsRepository) GetPublicTransitPassiveAggregates(ctx context.Context, since, until time.Time, bucketSeconds int64) (result []service.PublicTransitPassiveAggregate, err error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("nil ops repository")
	}
	if since.IsZero() || until.IsZero() || since.After(until) {
		return nil, fmt.Errorf("invalid passive monitoring window")
	}
	if bucketSeconds <= 0 {
		return nil, fmt.Errorf("invalid passive monitoring bucket")
	}
	q := `
SELECT m.bucket_start, m.platform, m.group_id, g.name, m.model,
	m.success_requests + m.error_requests, m.success_requests, m.error_requests,
	m.duration_sum_ms, m.duration_count, m.ttft_sum_ms, m.ttft_count,
	m.input_tokens, m.cache_creation_tokens, m.cache_read_tokens
FROM channel_monitor_v2_metrics_rollup m
JOIN groups g ON g.id = m.group_id AND g.status = 'active' AND NOT g.is_exclusive AND g.deleted_at IS NULL
WHERE m.bucket_seconds = $3 AND m.bucket_start >= $1 AND m.bucket_start < $2
ORDER BY m.platform, m.group_id, m.model, m.bucket_start`

	rows, err := r.db.QueryContext(ctx, q, since.UTC(), until.UTC(), bucketSeconds)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
	}()

	result = make([]service.PublicTransitPassiveAggregate, 0)
	for rows.Next() {
		var bucketStart time.Time
		var platform, groupName, model string
		var groupID sql.NullInt64
		var requestCount, successCount, errorCount, latencySum, latencySamples, ttftSum, ttftSamples int64
		var inputTokens, cacheCreationTokens, cacheReadTokens int64
		if err := rows.Scan(&bucketStart, &platform, &groupID, &groupName, &model, &requestCount, &successCount, &errorCount, &latencySum, &latencySamples, &ttftSum, &ttftSamples, &inputTokens, &cacheCreationTokens, &cacheReadTokens); err != nil {
			return nil, err
		}
		platform = strings.TrimSpace(platform)
		model = strings.TrimSpace(model)
		if platform == "" || model == "" {
			continue
		}
		var gid *int64
		if groupID.Valid && groupID.Int64 != 0 {
			v := groupID.Int64
			gid = &v
		}
		result = append(result, service.PublicTransitPassiveAggregate{
			BucketStart: &bucketStart, Platform: platform, GroupID: gid, GroupName: strings.TrimSpace(groupName), Model: model,
			RequestCount: requestCount, SuccessCount: successCount, ErrorCount: errorCount,
			TotalLatencyMs: latencySum, LatencySamples: latencySamples,
			TotalTTFTMs: ttftSum, TTFTSamples: ttftSamples,
			InputTokens: inputTokens, CacheCreate: cacheCreationTokens, CacheRead: cacheReadTokens,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
