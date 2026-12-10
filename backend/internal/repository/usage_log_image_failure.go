package repository

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Only historical empty image ledger rows need this lookup. Successful/free
// images and token traffic must not inherit an earlier retry's error.
func isEmptyImageUsage(log *service.UsageLog) bool {
	if log == nil || log.ID <= 0 || log.UserID <= 0 || log.APIKeyID <= 0 || log.AccountID <= 0 ||
		log.RequestID == "" || log.CreatedAt.IsZero() || log.ImageCount != 0 ||
		log.ActualCost != 0 || log.TotalCost != 0 || log.InputTokens != 0 || log.OutputTokens != 0 ||
		log.CacheReadTokens != 0 || log.CacheCreationTokens != 0 ||
		log.ImageInputTokens != 0 || log.ImageOutputTokens != 0 {
		return false
	}
	if log.InboundEndpoint != nil && (*log.InboundEndpoint == "/v1/images/generations" || *log.InboundEndpoint == "/v1/images/edits") {
		return true
	}
	return log.BillingMode != nil && *log.BillingMode == "image"
}

func (r *usageLogRepository) hydrateImageFailureReasons(ctx context.Context, logs []service.UsageLog) error {
	var candidates []*service.UsageLog
	for i := range logs {
		if isEmptyImageUsage(&logs[i]) {
			candidates = append(candidates, &logs[i])
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for len(candidates) > 0 {
		n := min(len(candidates), 100)
		if err := r.loadImageFailureReasons(ctx, candidates[:n]); err != nil {
			return err
		}
		candidates = candidates[n:]
	}
	return nil
}

func (r *usageLogRepository) loadImageFailureReasons(ctx context.Context, logs []*service.UsageLog) error {
	args := make([]any, 0, len(logs)*8)
	values := make([]string, 0, len(logs))
	byID := make(map[int64]*service.UsageLog, len(logs))
	for _, log := range logs {
		clientID := ""
		if strings.HasPrefix(log.RequestID, "client:") {
			clientID = strings.TrimPrefix(log.RequestID, "client:")
		}
		i := len(args)
		values = append(values, fmt.Sprintf("($%d::bigint,$%d::bigint,$%d::bigint,$%d::bigint,$%d::bigint,$%d::text,$%d::text,$%d::timestamptz)",
			i+1, i+2, i+3, i+4, i+5, i+6, i+7, i+8))
		args = append(args, log.ID, log.UserID, log.APIKeyID, log.AccountID, log.GroupID, log.RequestID, clientID, log.CreatedAt)
		byID[log.ID] = log
	}
	// Exact, indexed request identities + tenant/account/group + a bounded
	// completion window prevent cross-user/client-ID collisions. Only the final
	// matching failure is considered; recovered attempts (2xx) are excluded.
	// Ops stores stream machine codes in report_metadata.code and types in
	// error_type. Exact safety codes take precedence over message heuristics.
	query := `WITH targets(usage_id,user_id,api_key_id,account_id,group_id,request_id,client_request_id,created_at) AS (VALUES ` + strings.Join(values, ",") + `)
SELECT t.usage_id, CASE WHEN
  lower(trim(e.report_metadata->>'code')) IN ('moderation_blocked','content_filter','content_policy_violation')
  OR lower(trim(e.error_type)) IN ('moderation_blocked','content_filter','content_policy_violation')
  OR lower(trim(e.provider_error_code)) IN ('moderation_blocked','content_filter','content_policy_violation')
  OR (concat_ws(' ',e.provider_error_code,e.error_message,e.upstream_error_message)
      ~* 'safety system|safety policy|content.policy|content.filter|moderation_blocked'
    AND concat_ws(' ',e.error_message,e.upstream_error_message)
      !~* 'unrecognized request argument|unknown parameter|unsupported parameter|unexpected parameter|invalid parameter|invalid value|unrecognized parameter')
  THEN 'safety_rejected' ELSE 'request_failed' END
FROM targets t JOIN LATERAL (
  SELECT e.status_code,e.provider_error_code,e.error_type,e.report_metadata,e.error_message,e.upstream_error_message
  FROM ops_error_logs e
  WHERE e.user_id=t.user_id AND e.api_key_id=t.api_key_id AND e.account_id=t.account_id
    AND e.group_id IS NOT DISTINCT FROM t.group_id
    AND e.created_at>=t.created_at-interval '1 minute'
    AND e.created_at<t.created_at+interval '1 minute'
    AND NOT e.is_count_tokens
    AND (e.request_id=t.request_id OR (t.client_request_id<>'' AND
      (e.client_request_id=t.client_request_id OR e.request_id=t.client_request_id)))
  ORDER BY e.created_at DESC,e.id DESC LIMIT 1
) e ON true WHERE e.status_code>=400`
	rows, err := r.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var reason string
		if err := rows.Scan(&id, &reason); err != nil {
			return err
		}
		if log := byID[id]; log != nil {
			log.ImageFailureReason = reason
		}
	}
	return rows.Err()
}
