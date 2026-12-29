package repository

// Averages over billed text usage. A latency sample does not establish stream success.
// Token columns are int4. Widen before adding so the sum cannot overflow.
// Explicit media predicates let PostgreSQL use column statistics for grouping.
const performanceUsageColumns = `
   AVG(output_tokens * 1000.0 / NULLIF(duration_ms, 0)) FILTER (WHERE output_tokens >= 2 AND duration_ms > 0) AS tps,
   COUNT(*) FILTER (WHERE output_tokens >= 2 AND duration_ms > 0) AS tps_n,
   AVG(first_token_ms) FILTER (WHERE stream AND output_tokens >= 2 AND first_token_ms BETWEEN 0 AND duration_ms) AS ttft,
   COUNT(*) FILTER (WHERE stream AND output_tokens >= 2 AND first_token_ms BETWEEN 0 AND duration_ms) AS ttft_n,
   AVG(100.0 * cache_read_tokens / NULLIF(input_tokens::bigint + cache_read_tokens + cache_creation_tokens, 0))
     FILTER (WHERE input_tokens >= 0 AND cache_read_tokens >= 0 AND cache_creation_tokens >= 0) AS cache_percent,
   COUNT(*) FILTER (WHERE input_tokens >= 0 AND cache_read_tokens >= 0 AND cache_creation_tokens >= 0
     AND input_tokens::bigint + cache_read_tokens + cache_creation_tokens > 0) AS cache_n
 FROM usage_logs
 WHERE account_id = ANY($1) AND created_at >= $2 AND created_at <= $3
   AND (image_count IS NULL OR image_count = 0) AND (image_output_tokens IS NULL OR image_output_tokens = 0)
   AND COALESCE(billing_mode, 'token') NOT IN ('image','video')`

// Sort one mean per active user instead of every request. These approximate
// percentiles use all valid samples in each mean. The 20-request weight cap
// belongs only to model scoring averages and would distort the distribution.
const performancePercentiles = `,
   percentile_cont(0.95) WITHIN GROUP (ORDER BY cache_percent) AS cache_p95_percent,
   percentile_cont(0.25) WITHIN GROUP (ORDER BY ttft) AS p25_ttft_ms`

const accountAverages = `
   SUM(tps*tps_n)/NULLIF(SUM(tps_n),0) AS tps, SUM(tps_n)::bigint AS tps_n,
   SUM(ttft*ttft_n)/NULLIF(SUM(ttft_n),0) AS ttft, SUM(ttft_n)::bigint AS ttft_n,
   SUM(cache_percent*cache_n)/NULLIF(SUM(cache_n),0) AS cache_percent, SUM(cache_n)::bigint AS cache_n`
const modelAverages = `
   SUM(tps * LEAST(tps_n, $5::bigint)) / NULLIF(SUM(LEAST(tps_n, $5::bigint)), 0) AS tps, SUM(tps_n)::bigint AS tps_n,
   SUM(ttft * LEAST(ttft_n, $5::bigint)) / NULLIF(SUM(LEAST(ttft_n, $5::bigint)), 0) AS ttft, SUM(ttft_n)::bigint AS ttft_n,
   SUM(cache_percent * LEAST(cache_n, $5::bigint)) / NULLIF(SUM(LEAST(cache_n, $5::bigint)), 0) AS cache_percent, SUM(cache_n)::bigint AS cache_n`

var (
	performanceMetricsSQL      = performanceSQL(false, true)
	modelPerformanceMetricsSQL = performanceSQL(true, true)
	accountDecisionSQL         = performanceSQL(false, false)
	modelDecisionSQL           = performanceSQL(true, false)
)

// Synchronous analysis and monitor decisions retain the original scan bounds.
// Only background refreshes compute the extra display columns.
func performanceSQL(model, display bool) string {
	usage := `WITH usage AS (SELECT account_id,` + performanceUsageColumns + ` GROUP BY account_id), `
	if model || display {
		scope, averages := "", accountAverages
		if model {
			scope = ` AND COALESCE(NULLIF(requested_model,''),model) = $4`
			averages = modelAverages
		}
		if display {
			averages += performancePercentiles
		}
		usage = `WITH usage_users AS (
 SELECT account_id,user_id,` + performanceUsageColumns + scope + `
 GROUP BY account_id,user_id
), usage AS (
 SELECT account_id,` + averages + `
 FROM usage_users GROUP BY account_id
), `
	}
	lower := "$2"
	buckets := ""
	displayColumns := `NULL,NULL,NULL,0,NULL,0,NULL,0`
	if display {
		lower = `LEAST($2::timestamptz,$3::timestamptz - interval '180 minutes')`
		buckets = `,
   AVG(CASE WHEN failed THEN 100.0 ELSE 0 END) FILTER (WHERE started >= $3::timestamptz - interval '30 minutes') AS d30,
   COUNT(*) FILTER (WHERE started >= $3::timestamptz - interval '30 minutes') AS n30,
   AVG(CASE WHEN failed THEN 100.0 ELSE 0 END) FILTER (WHERE started >= $3::timestamptz - interval '60 minutes') AS d60,
   COUNT(*) FILTER (WHERE started >= $3::timestamptz - interval '60 minutes') AS n60,
   AVG(CASE WHEN failed THEN 100.0 ELSE 0 END) FILTER (WHERE started >= $3::timestamptz - interval '180 minutes') AS d180,
   COUNT(*) FILTER (WHERE started >= $3::timestamptz - interval '180 minutes') AS n180`
		displayColumns = `u.cache_p95_percent, u.p25_ttft_ms, q.d30, COALESCE(q.n30,0), q.d60, COALESCE(q.n60,0), q.d180, COALESCE(q.n180,0)`
	}
	rounds := `rounds AS (
 SELECT p.account_id,p.id,r.quality_round_id,MIN(r.started_at) AS started,
 bool_or(r.pelican_config @> '{"quality_429_streak":3,"quality_http_status":429}' OR r.quality_judgment->>'verdict'='incorrect' AND r.status='failed' AND r.error_message IN ('answer_mismatch','state_degraded')
    AND (COALESCE(r.pelican_config->>'question_kind','')<>'random_reasoning'
      OR r.pelican_config->'quality_batch'->>'decision'='peer_passed')) AS failed,
 bool_and(COALESCE(r.quality_judgment->>'verdict'='correct' AND r.status='success'
    AND (COALESCE(r.pelican_config->>'question_kind','')<>'random_reasoning'
      OR r.pelican_config->'quality_batch'->>'decision'='passed'),false)) AS passed
 FROM scheduled_test_plans p JOIN scheduled_test_results r ON r.plan_id=p.id
 WHERE p.account_id=ANY($1) AND p.enabled AND jsonb_typeof(p.pelican_config->'quality')='object'
 -- Probe records are created after execution. The indexed completion-time
 -- lower bound preserves the entire round (event-time HAVING below is final).
 AND r.created_at >= ` + lower + `
 AND r.quality_round_id<>''
 GROUP BY p.account_id,p.id,r.quality_round_id
 HAVING MIN(r.started_at)>=` + lower + ` AND MAX(r.finished_at)<=$3 AND MIN(r.started_at)>=MAX(p.updated_at)
 AND bool_and(r.finished_at IS NOT NULL AND r.finished_at>=r.started_at)
 AND bool_and(r.quality_action NOT IN ('','stale_run','comparison_pending'))
 AND bool_and(COALESCE(r.pelican_config->>'parallel_count','1') ~ '^[1-8]$')
 AND bool_and(r.pelican_config->'model_ids' IS NULL OR
  (jsonb_typeof(r.pelican_config->'model_ids')='array'
   AND jsonb_array_length(CASE WHEN jsonb_typeof(r.pelican_config->'model_ids')='array' THEN r.pelican_config->'model_ids' ELSE '[]'::jsonb END)<=50))
 AND COUNT(*)=MAX(CASE WHEN COALESCE(r.pelican_config->>'parallel_count','1') ~ '^[1-8]$'
  THEN COALESCE(r.pelican_config->>'parallel_count','1')::int *
   GREATEST(1,jsonb_array_length(CASE WHEN jsonb_typeof(r.pelican_config->'model_ids')='array' THEN r.pelican_config->'model_ids' ELSE '[]'::jsonb END)) END)
 ), quality AS (
 SELECT account_id,
   100.0*COUNT(*) FILTER(WHERE failed AND started >= $2)/NULLIF(COUNT(*) FILTER(WHERE started >= $2),0) AS degraded,
   COUNT(*) FILTER(WHERE started >= $2) AS quality_n` + buckets + `
 FROM rounds WHERE passed OR failed GROUP BY account_id
)
`
	return usage + rounds + `SELECT ids.id,u.tps,COALESCE(u.tps_n,0),u.ttft,COALESCE(u.ttft_n,0),q.degraded,COALESCE(q.quality_n,0),
 COALESCE(m.config,'{}'),COALESCE(m.revision,0),COALESCE(m.paused,false),COALESCE(m.pause_generation,0),m.paused_at,COALESCE(m.reason,''),u.cache_percent,COALESCE(u.cache_n,0),` + displayColumns + `
FROM unnest($1::bigint[]) ids(id)
JOIN accounts a ON a.id=ids.id AND a.deleted_at IS NULL
LEFT JOIN usage u ON u.account_id=ids.id LEFT JOIN quality q ON q.account_id=ids.id
LEFT JOIN account_performance_monitors m ON m.account_id=ids.id
`

}
