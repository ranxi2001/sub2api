package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Strings from error bodies are classified inside PostgreSQL, never projected to the client/SDK.
const aiOpsCapacityPredicate = `((o.status_code=404 AND COALESCE(o.upstream_status_code,0)=0 AND o.account_id IS NULL
 AND o.error_type='model_not_found' AND o.error_message LIKE '%not supported by any configured account in this group%')
 OR (o.status_code=503 AND o.error_phase='routing' AND o.error_source='gateway' AND o.error_owner='platform'))`

func (r *accountRepository) AIOpsFoundation(ctx context.Context, scope service.AIOpsScope) (service.AIOpsFoundation, error) {
	out := service.AIOpsFoundation{SchemaVersion: 1, EvidenceID: uuid.NewString(), ObservedAt: time.Now().UTC(), Scope: scope, SLAScope: "group",
		Sources: map[string]string{"requests": "ok", "scheduling": "ok"}, Requests: []service.AIOpsRequestEvidence{}, Candidates: []service.AIOpsCandidate{},
		Limitations: []string{"group_sla_not_model_sla", "usage_is_not_delivery_proof", "configuration_eligibility_not_live_admission", "current_membership_not_historical"}}
	db, ok := r.sql.(aiOpsBeginner)
	if !ok {
		return out, service.ErrAIOpsUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout='8s'; SET LOCAL lock_timeout='1s'; SET LOCAL work_mem='8MB'`); err != nil {
		return out, err
	}
	var allowed []byte
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT name,platform,status,COALESCE(model_allowlist,'{}') FROM groups WHERE id=$1 AND deleted_at IS NULL`, scope.GroupID).Scan(&out.GroupName, &out.Platform, &status, &allowed); err != nil {
		return out, err
	}
	var groupModels service.GroupModelAllowlist
	if json.Unmarshal(allowed, &groupModels) != nil {
		return out, service.ErrAIOpsUnavailable
	}
	if status != "active" || !groupModels.Allows(scope.Model) {
		out.Limitations = append(out.Limitations, "group_model_not_allowed")
	}
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT DISTINCT o.api_key_id,COALESCE(NULLIF(o.client_request_id,''),NULLIF(regexp_replace(COALESCE(o.request_id,''),'^client:',''),''),'row:'||o.id::text)
 FROM ops_error_logs o WHERE o.group_id=$1 AND o.model=$2 AND o.created_at>=$3 AND o.created_at<$4 AND NOT COALESCE(o.is_count_tokens,false) AND `+aiOpsCapacityPredicate+`) x`, scope.GroupID, scope.Model, scope.Start, scope.End).Scan(&out.CapacityErrors); err != nil {
		return out, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_logs WHERE group_id=$1 AND model=$2 AND created_at>=$3 AND created_at<$4`, scope.GroupID, scope.Model, scope.Start, scope.End).Scan(&out.UsageRows); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `WITH e AS (SELECT DISTINCT ON (o.api_key_id,COALESCE(NULLIF(o.client_request_id,''),NULLIF(regexp_replace(COALESCE(o.request_id,''),'^client:',''),''),'row:'||o.id::text)) o.id,o.request_id,o.api_key_id,o.account_id,o.created_at,o.status_code,COALESCE(NULLIF(o.client_request_id,''),regexp_replace(COALESCE(o.request_id,''),'^client:','')) AS correlation_id,
 CASE WHEN `+aiOpsCapacityPredicate+` THEN 'capacity' ELSE 'other' END AS category
 FROM ops_error_logs o WHERE o.group_id=$1 AND o.model=$2 AND o.created_at>=$3 AND o.created_at<$4 AND o.status_code>=400 AND NOT COALESCE(o.is_count_tokens,false)
 ORDER BY o.api_key_id,COALESCE(NULLIF(o.client_request_id,''),NULLIF(regexp_replace(COALESCE(o.request_id,''),'^client:',''),''),'row:'||o.id::text),o.created_at DESC,o.id DESC),
 u AS (SELECT id,request_id,api_key_id,account_id,created_at,regexp_replace(COALESCE(request_id,''),'^client:','') AS correlation_id FROM usage_logs WHERE group_id=$1 AND model=$2 AND created_at>=$3 AND created_at<$4)
 SELECT e.id,'error',COALESCE(e.request_id,''),COALESCE(e.api_key_id,0),e.account_id,e.created_at,e.status_code,e.category,
 EXISTS(SELECT 1 FROM u WHERE u.api_key_id=e.api_key_id AND u.correlation_id=e.correlation_id AND e.correlation_id<>'') FROM e
 UNION ALL SELECT u.id,'usage',COALESCE(u.request_id,''),u.api_key_id,u.account_id,u.created_at,0,'usage_recorded',true FROM u
 WHERE NOT EXISTS(SELECT 1 FROM e WHERE e.api_key_id=u.api_key_id AND e.correlation_id=u.correlation_id AND u.correlation_id<>'')
 ORDER BY 6 DESC LIMIT 51`, scope.GroupID, scope.Model, scope.Start, scope.End)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v service.AIOpsRequestEvidence
		if err = rows.Scan(&v.ID, &v.Kind, &v.RequestID, &v.APIKeyID, &v.AccountID, &v.CreatedAt, &v.Status, &v.Category, &v.UsageRecorded); err != nil {
			_ = rows.Close()
			return out, err
		}
		out.Requests = append(out.Requests, v)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return out, err
	}
	if len(out.Requests) > 50 {
		out.Requests = out.Requests[:50]
		out.Sources["requests"] = "truncated"
	}
	candidates, err := readAIOpsFoundationCandidates(ctx, tx, scope, out.Platform, status == "active" && groupModels.Allows(scope.Model), false)
	if err != nil {
		return out, err
	}
	if len(candidates) > 200 {
		candidates = candidates[:200]
		out.Sources["scheduling"] = "truncated"
	}
	out.Candidates = candidates
	for _, v := range candidates {
		if v.ConfigEligible {
			out.EligibleCount++
		}
	}
	return out, tx.Commit()
}

func readAIOpsFoundationCandidates(ctx context.Context, tx *sql.Tx, scope service.AIOpsScope, platform string, groupAllowed, lock bool) ([]service.AIOpsCandidate, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE OF a"
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.name,a.platform,a.type,a.status,a.schedulable,a.ai_ops_revision,
 a.expires_at,a.rate_limit_reset_at,a.overload_until,a.temp_unschedulable_until,a.parent_account_id,
 COALESCE(a.credentials,'{}'),COALESCE(a.extra,'{}'),COALESCE(ag.allowed_models,'[]'),
 COALESCE((SELECT array_agg(group_id ORDER BY group_id) FROM account_groups WHERE account_id=a.id),'{}'),
 (COALESCE(c.ai_paused,false) OR EXISTS(SELECT 1 FROM account_performance_monitors m WHERE m.account_id=a.id AND (m.paused OR m.config->>'enabled'='true'))),
 EXISTS(SELECT 1 FROM account_schedulable_timers t WHERE t.account_id=a.id AND t.status='pending'),
 EXISTS(SELECT 1 FROM scheduled_test_plans t WHERE t.account_id=a.id AND t.pelican_config->'quality' IS NOT NULL)
 FROM accounts a JOIN account_groups ag ON ag.account_id=a.id AND ag.group_id=$1 LEFT JOIN ai_ops_controls c ON c.account_id=a.id
 WHERE a.deleted_at IS NULL ORDER BY a.id LIMIT 201`+suffix, scope.GroupID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.AIOpsCandidate{}
	for rows.Next() {
		var a service.Account
		var v service.AIOpsCandidate
		var credentials, extra, models []byte
		var timer, quality, controlled bool
		if err = rows.Scan(&a.ID, &a.Name, &a.Platform, &a.Type, &a.Status, &a.Schedulable, &v.Revision, &a.ExpiresAt, &a.RateLimitResetAt, &a.OverloadUntil, &a.TempUnschedulableUntil, &a.ParentAccountID, &credentials, &extra, &models, pq.Array(&v.GroupIDs), &controlled, &timer, &quality); err != nil {
			return nil, err
		}
		var allowed []string
		if json.Unmarshal(credentials, &a.Credentials) != nil || json.Unmarshal(extra, &a.Extra) != nil || json.Unmarshal(models, &allowed) != nil {
			return nil, service.ErrAIOpsUnavailable
		}
		a.AutoPauseOnExpired = true
		a.AccountGroups = []service.AccountGroup{{AccountID: a.ID, GroupID: scope.GroupID, AllowedModels: allowed}}
		v.ID = a.ID
		v.Name = a.Name
		v.Platform = a.Platform
		v.Type = a.Type
		v.Schedulable = a.Schedulable
		v.Reasons = []string{}
		v.ModelSupported = groupAllowed && a.Platform == platform && a.IsModelSupportedInGroup(&scope.GroupID, scope.Model)
		if !v.ModelSupported {
			v.Reasons = append(v.Reasons, "model_not_supported")
		}
		if a.Status != service.StatusActive {
			v.Reasons = append(v.Reasons, "account_not_active")
		}
		if !a.Schedulable {
			v.Reasons = append(v.Reasons, "scheduling_off")
		}
		was := a.Schedulable
		a.Schedulable = true
		if !a.IsSchedulable() {
			v.Reasons = append(v.Reasons, "quota_cooldown_or_expired")
		}
		if a.GetModelRateLimitRemainingTime(scope.Model) > 0 {
			v.Reasons = append(v.Reasons, "model_cooldown")
		}
		if controlled || quality || a.Extra["quality_model_isolation"] != nil {
			v.Reasons = append(v.Reasons, "managed_restriction")
		}
		if a.IsShadow() {
			v.Reasons = append(v.Reasons, "shadow_account")
		}
		v.ConfigEligible = was && len(v.Reasons) == 0
		// Timers and other controllers cannot be silently overridden by emergency writes.
		if timer {
			v.Reasons = append(v.Reasons, "scheduled_control")
		}
		if !was {
			if reason := service.EmergencyBackupBalance(&a, time.Now()); reason != "" {
				v.Reasons = append(v.Reasons, reason)
			}
			if key, ok := a.Credentials["api_key"].(string); !ok || key == "" {
				v.Reasons = append(v.Reasons, "credentials_missing")
			}
		}
		v.BackupEligible = !was && len(v.Reasons) == 1 && v.Reasons[0] == "scheduling_off" && a.Type == service.AccountTypeAPIKey
		out = append(out, v)
	}
	return out, rows.Err()
}
