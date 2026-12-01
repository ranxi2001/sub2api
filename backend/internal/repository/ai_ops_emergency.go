package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

func (r *accountRepository) ListAIOpsFallbackPolicies(ctx context.Context) ([]service.AIOpsFallbackPolicy, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT id,revision,config FROM ai_ops_fallback_policies ORDER BY id LIMIT 21`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.AIOpsFallbackPolicy{}
	for rows.Next() {
		var p service.AIOpsFallbackPolicy
		var raw []byte
		if err = rows.Scan(&p.ID, &p.Revision, &raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &p) != nil {
			return nil, service.ErrAIOpsUnavailable
		}
		out = append(out, p)
	}
	if len(out) > 20 {
		return nil, service.ErrAIOpsBlocked
	}
	return out, rows.Err()
}
func (r *accountRepository) SaveAIOpsFallbackPolicy(ctx context.Context, p service.AIOpsFallbackPolicy, actor int64) (service.AIOpsFallbackPolicy, error) {
	if !p.Valid() {
		return p, service.ErrAIOpsBlocked
	}
	tx, err := r.aiOpsTx(ctx)
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback() }()
	if p.ID == 0 {
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_ops_fallback_policies`).Scan(&count); err != nil {
			return p, err
		}
		if count >= 20 || p.Revision != 0 {
			return p, service.ErrAIOpsBlocked
		}
	} else {
		var groupID, rev int64
		var model string
		if err = tx.QueryRowContext(ctx, `SELECT group_id,model,revision FROM ai_ops_fallback_policies WHERE id=$1 FOR UPDATE`, p.ID).Scan(&groupID, &model, &rev); err != nil {
			return p, err
		}
		if rev != p.Revision || groupID != p.GroupID || model != p.Model {
			return p, service.ErrAIOpsConflict
		}
	}
	if p.Mode == "automatic" {
		if unsupported, e := aiOpsRegionalUnsupported(ctx, tx); e != nil {
			return p, e
		} else if unsupported {
			return p, service.ErrAIOpsBlocked
		}
		candidates, e := emergencyCandidates(ctx, tx, p)
		if e != nil {
			return p, e
		}
		for _, backup := range p.Backups {
			found := false
			for _, candidate := range candidates {
				if candidate.ID == backup.AccountID && candidate.Revision == backup.Revision && candidate.BackupEligible && len(candidate.GroupIDs) == 1 {
					found = true
				}
			}
			if !found {
				return p, service.ErrAIOpsBlocked
			}
		}
	}
	p.Revision++
	if p.ID == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO ai_ops_fallback_policies(group_id,model,revision,config,actor_id) VALUES($1,$2,$3,'{}',$4) RETURNING id`, p.GroupID, p.Model, p.Revision, actor).Scan(&p.ID)
		if err != nil {
			return p, err
		}
	}
	raw, _ := json.Marshal(p)
	_, err = tx.ExecContext(ctx, `UPDATE ai_ops_fallback_policies SET revision=$1,config=$2,actor_id=$3,updated_at=NOW() WHERE id=$4`, p.Revision, string(raw), actor, p.ID)
	if err != nil {
		return p, err
	}
	// Cancel only unexecuted evidence when the policy changes. Committed actions remain observable.
	_, err = tx.ExecContext(ctx, `UPDATE ai_ops_capacity_incidents SET status='superseded',data=jsonb_set(data,'{status}','"superseded"'),updated_at=NOW() WHERE policy_id=$1 AND status IN ('observing','blocked') AND COALESCE((data->>'account_id')::bigint,0)=0`, p.ID)
	if err != nil {
		return p, err
	}
	return p, tx.Commit()
}
func emergencyCandidates(ctx context.Context, tx *sql.Tx, p service.AIOpsFallbackPolicy) ([]service.AIOpsCandidate, error) {
	var platform, status string
	var raw []byte
	var messages bool
	if err := tx.QueryRowContext(ctx, `SELECT platform,status,COALESCE(model_allowlist,'{}'),allow_messages_dispatch FROM groups WHERE id=$1 AND deleted_at IS NULL FOR SHARE`, p.GroupID).Scan(&platform, &status, &raw, &messages); err != nil {
		return nil, err
	}
	var models service.GroupModelAllowlist
	if json.Unmarshal(raw, &models) != nil {
		return nil, service.ErrAIOpsUnavailable
	}
	// First execution adapter handles ordinary OpenAI groups. Mixed/composite/dispatch paths need their own admission adapter.
	if platform != service.PlatformOpenAI || status != "active" || messages || !models.Allows(p.Model) {
		return nil, service.ErrAIOpsBlocked
	}
	candidates, err := readAIOpsFoundationCandidates(ctx, tx, service.AIOpsScope{GroupID: p.GroupID, Model: p.Model}, platform, true, true)
	if len(candidates) > 200 {
		return nil, service.ErrAIOpsBlocked
	}
	return candidates, err
}
func (r *accountRepository) ListAIOpsCapacityIncidents(ctx context.Context) ([]service.AIOpsCapacityIncident, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT data FROM ai_ops_capacity_incidents ORDER BY updated_at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.AIOpsCapacityIncident{}
	for rows.Next() {
		var raw []byte
		var v service.AIOpsCapacityIncident
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &v) != nil {
			return nil, service.ErrAIOpsUnavailable
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func storeCapacityIncident(ctx context.Context, tx *sql.Tx, v service.AIOpsCapacityIncident) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ai_ops_capacity_incidents(id,policy_id,status,data) VALUES($1,$2,$3,$4)
 ON CONFLICT(id) DO UPDATE SET status=EXCLUDED.status,data=EXCLUDED.data,updated_at=NOW()`, v.ID, v.PolicyID, v.Status, string(raw))
	return err
}
func (r *accountRepository) AIOpsEmergencyTick(ctx context.Context, writeEnabled bool, capture func(context.Context, service.AIOpsScope) (service.AIOpsFoundation, error)) error {
	policies, err := r.ListAIOpsFallbackPolicies(ctx)
	if err != nil {
		return err
	}
	// Rotate the first scope so bounded cycles cannot permanently starve later groups.
	if len(policies) > 0 {
		offset := int(time.Now().Unix()/15) % len(policies)
		policies = append(policies[offset:], policies[:offset]...)
	}
	var lastErr error
	for _, p := range policies {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = r.aiOpsEmergencyPolicyTick(ctx, p, writeEnabled, capture); err != nil {
			lastErr = err
			continue
		}
	}
	return lastErr
}
func (r *accountRepository) aiOpsEmergencyPolicyTick(ctx context.Context, p service.AIOpsFallbackPolicy, writeEnabled bool, captures ...func(context.Context, service.AIOpsScope) (service.AIOpsFoundation, error)) error {
	now := time.Now().UTC()
	scope := service.AIOpsScope{GroupID: p.GroupID, Model: p.Model, Start: now.Add(-2 * time.Minute), End: now}
	// Read-only evidence capture occurs outside the short mutation transaction.
	capture := r.AIOpsFoundation
	if len(captures) > 0 && captures[0] != nil {
		capture = captures[0]
	}
	evidence, err := capture(ctx, scope)
	if err != nil {
		return err
	}
	tx, err := r.aiOpsTx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var raw []byte
	var revision int64
	if err = tx.QueryRowContext(ctx, `SELECT revision,config FROM ai_ops_fallback_policies WHERE id=$1 FOR UPDATE`, p.ID).Scan(&revision, &raw); err != nil {
		return err
	}
	if time.Since(evidence.ObservedAt) > 30*time.Second {
		return nil
	}
	if revision != p.Revision {
		return nil
	}
	var v service.AIOpsCapacityIncident
	err = tx.QueryRowContext(ctx, `SELECT data FROM ai_ops_capacity_incidents WHERE policy_id=$1 AND status IN ('observing','blocked','propagation_pending','observing_recovery','inconclusive') ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, p.ID).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && json.Unmarshal(raw, &v) != nil {
		return service.ErrAIOpsUnavailable
	}
	if v.ActivatedAt != nil {
		return r.observeEmergency(ctx, tx, v, evidence, now)
	}
	if p.Mode == "disabled" {
		return nil
	}
	if evidence.Sources["scheduling"] != "ok" {
		return nil
	}
	if evidence.CapacityErrors < p.MinErrors || evidence.EligibleCount > 0 {
		if v.ID != "" {
			v.Status = "resolved_without_action"
			v.LastObserved = now
			if err = storeCapacityIncident(ctx, tx, v); err != nil {
				return err
			}
			return tx.Commit()
		}
		return nil
	}
	if v.ID == "" {
		v = service.AIOpsCapacityIncident{ID: uuid.NewString(), PolicyID: p.ID, PolicyRevision: p.Revision, Scope: scope, Status: "observing", FirstObserved: now}
	}
	if now.Sub(v.LastObserved) > 45*time.Second && !v.LastObserved.IsZero() {
		v.FirstObserved = now
	}
	v.LastObserved = now
	// Keep the first evidence version stable for investigation deduplication.
	if v.Evidence == nil {
		v.EvidenceID = evidence.EvidenceID
		v.Evidence = &evidence
	}
	v.EvidenceID = v.Evidence.EvidenceID
	v.CapacityErrors = v.Evidence.CapacityErrors
	v.EligibleCount = v.Evidence.EligibleCount
	v.Status = "observing"
	v.Reason = "confirmation_pending"
	if now.Sub(v.FirstObserved) >= time.Duration(p.ConfirmationSeconds)*time.Second {
		v.Status = "blocked"
		v.Reason = "observe_only"
		if p.Mode == "automatic" && writeEnabled {
			if err = r.activateEmergency(ctx, tx, p, &v, now); err != nil {
				return err
			}
			if v.ActivatedAt != nil {
				v.ActionEvidence = &evidence
			}
		} else if !writeEnabled {
			v.Reason = "execution_disabled"
		}
	}
	if err = storeCapacityIncident(ctx, tx, v); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if v.AccountID > 0 {
		r.syncSchedulerAccountSnapshot(ctx, v.AccountID)
	}
	return nil
}
func (r *accountRepository) activateEmergency(ctx context.Context, tx *sql.Tx, p service.AIOpsFallbackPolicy, v *service.AIOpsCapacityIncident, now time.Time) error {
	existing, err := readAIOpsPolicy(ctx, tx)
	if err != nil {
		return err
	}
	if existing.Halted {
		v.Reason = "global_halt"
		return nil
	}
	if unsupported, e := aiOpsRegionalUnsupported(ctx, tx); e != nil {
		return e
	} else if unsupported {
		v.Reason = "unsupported_topology"
		return nil
	}
	var count int
	var last sql.NullTime
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FILTER(WHERE (data->>'activated_at')::timestamptz>=date_trunc('day',NOW() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),MAX((data->>'activated_at')::timestamptz) FROM ai_ops_capacity_incidents WHERE data->>'activated_at' IS NOT NULL`).Scan(&count, &last); err != nil {
		return err
	}
	if count >= p.DailyLimit {
		v.Reason = "daily_budget"
		return nil
	}
	if last.Valid && now.Sub(last.Time) < time.Duration(p.CooldownSeconds)*time.Second {
		v.Reason = "cooldown"
		return nil
	}
	candidates, err := emergencyCandidates(ctx, tx, p)
	if errors.Is(err, service.ErrAIOpsBlocked) {
		v.Reason = "unsupported_scope"
		return nil
	}
	if err != nil {
		return err
	}
	for _, c := range candidates {
		if c.ConfigEligible {
			v.Reason = "capacity_changed"
			return nil
		}
	}
	v.Reason = "no_eligible_backup"
	for _, b := range p.Backups {
		for _, c := range candidates {
			if c.ID != b.AccountID || c.Revision != b.Revision || !c.BackupEligible || len(c.GroupIDs) != 1 {
				continue
			}
			var next int64
			err = tx.QueryRowContext(ctx, `UPDATE accounts SET schedulable=true,updated_at=NOW() WHERE id=$1 AND ai_ops_revision=$2 AND NOT schedulable AND status='active' AND deleted_at IS NULL RETURNING ai_ops_revision`, b.AccountID, b.Revision).Scan(&next)
			if err != nil {
				return err
			}
			if err = enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountChanged, &b.AccountID, nil, nil); err != nil {
				return err
			}
			v.AccountID = b.AccountID
			v.AccountRevision = next
			v.ActivatedAt = &now
			v.Status = "propagation_pending"
			v.Reason = "backup_enabled"
			return nil
		}
	}
	return nil
}
func (r *accountRepository) observeEmergency(ctx context.Context, tx *sql.Tx, v service.AIOpsCapacityIncident, e service.AIOpsFoundation, now time.Time) error {
	v.LastObserved = now
	var sched bool
	var rev int64
	if err := tx.QueryRowContext(ctx, `SELECT schedulable,ai_ops_revision FROM accounts WHERE id=$1 AND deleted_at IS NULL`, v.AccountID).Scan(&sched, &rev); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		v.Status = "conflict"
		v.Reason = "account_removed"
	} else if !sched || rev != v.AccountRevision {
		v.Status = "conflict"
		v.Reason = "account_changed"
	} else {
		if v.PropagatedAt == nil && r.schedulerCache != nil {
			cached, err := r.schedulerCache.GetAccount(ctx, v.AccountID)
			if err == nil && cached != nil && cached.Schedulable && !cached.UpdatedAt.Before(*v.ActivatedAt) {
				v.PropagatedAt = &now
				v.Status = "observing_recovery"
				v.Reason = "awaiting_natural_traffic"
			}
		}
		if v.PropagatedAt != nil {
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_logs WHERE account_id=$1 AND group_id=$2 AND model=$3 AND created_at>=$4 AND created_at<=$5 AND duration_ms IS NOT NULL AND duration_ms>=0 AND created_at-duration_ms*interval '1 millisecond'>=$4
 AND NOT EXISTS(SELECT 1 FROM ops_error_logs o WHERE o.api_key_id=usage_logs.api_key_id AND o.group_id=$2 AND o.created_at>=$4 AND o.created_at<=$5 AND o.status_code>=400
 AND COALESCE(NULLIF(o.client_request_id,''),regexp_replace(COALESCE(o.request_id,''),'^client:',''))=regexp_replace(usage_logs.request_id,'^client:','') AND usage_logs.request_id<>'')`, v.AccountID, v.Scope.GroupID, v.Scope.Model, *v.PropagatedAt, now).Scan(&v.RecoveryUsage); err != nil {
				return err
			}
			if v.RecoveryUsage >= 3 && e.CapacityErrors == 0 && e.EligibleCount > 0 {
				v.Status = "recovered"
				v.Reason = "natural_usage_observed"
			}
		}
		if now.Sub(*v.ActivatedAt) > 10*time.Minute && v.Status != "recovered" {
			v.Status = "inconclusive"
			v.Reason = "propagation_or_recovery_unconfirmed"
		}
	}
	if err := storeCapacityIncident(ctx, tx, v); err != nil {
		return err
	}
	return tx.Commit()
}
