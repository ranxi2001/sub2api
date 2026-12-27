package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *scheduledTestPlanRepository) ListProbePlans(ctx context.Context, due *time.Time, limit int) ([]*service.ScheduledTestPlan, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,account_id,model_id,cron_expression,enabled,max_results,auto_recover,last_run_at,next_run_at,created_at,updated_at,pelican_config,running_until
 FROM scheduled_test_plans WHERE pelican_config->>'probe_monitor'='true' AND pelican_config->>'caliber'='direct_serial'
 AND ($1::timestamptz IS NULL OR (enabled AND next_run_at<=$1 AND (running_until IS NULL OR running_until<$1)))
 ORDER BY next_run_at,id LIMIT NULLIF($2::int,0)`, due, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanPlans(rows)
}

func reserveProbe(ctx context.Context, tx *sql.Tx, plan *service.ScheduledTestPlan, now time.Time) (bool, error) {
	cfg := plan.ProbeSettings
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('account-probe-capacity',0))`); err != nil {
		return false, err
	}
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_test_plans WHERE pelican_config->>'probe_monitor'='true' AND running_until>$1`, now).Scan(&active); err != nil {
		return false, err
	}
	if active >= cfg.MaxConcurrency {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO account_probe_states(account_id,plan_id) VALUES($1,$2) ON CONFLICT(account_id) DO NOTHING`, plan.AccountID, plan.ID); err != nil {
		return false, err
	}
	if plan.ManualQualityRun {
		return true, nil
	}
	var runs int64
	var last, lastCiallo *time.Time
	if err := tx.QueryRowContext(ctx, `SELECT run_count,last_started_at,last_ciallo_attempt FROM account_probe_states WHERE plan_id=$1 FOR UPDATE`, plan.ID).Scan(&runs, &last, &lastCiallo); err != nil {
		return false, err
	}
	if last != nil && now.Before(last.Add(time.Duration(cfg.IntervalSeconds)*time.Second)) {
		return false, nil
	}
	ciallo := cfg.DueCiallo(runs+1, lastCiallo, now)
	if ciallo {
		snapshot := *plan.PelicanConfig
		snapshot.QuestionKind = service.QualityCialloQuestionKind
		snapshot.Prompt = service.QualityCialloQuestionKind
		plan.PelicanConfig = &snapshot
	}
	_, err := tx.ExecContext(ctx, `UPDATE account_probe_states SET run_count=run_count+1,last_started_at=$2,last_ciallo_attempt=CASE WHEN $3 THEN $2 ELSE last_ciallo_attempt END WHERE plan_id=$1`, plan.ID, now, ciallo)
	return err == nil, err
}

func (r *scheduledTestPlanRepository) TriggerProbeDeep(ctx context.Context, id int64) error {
	result, err := r.db.ExecContext(ctx, `UPDATE scheduled_test_plans SET next_run_at=NOW(), updated_at=NOW(),
 pelican_config=pelican_config || jsonb_build_object('_manual_quality_run',true,'_manual_quality_run_id',gen_random_uuid()::text)
 WHERE account_id=$1 AND enabled AND pelican_config->>'probe_monitor'='true' AND pelican_config->>'caliber'='direct_serial'
 AND pelican_config->>'_manual_quality_run' IS DISTINCT FROM 'true' AND (running_until IS NULL OR running_until<NOW())`, id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return fmt.Errorf("probe must be enabled and idle")
	}
	return nil
}

func (r *scheduledTestPlanRepository) ListProbeStates(ctx context.Context, planID int64) ([]service.ProbeState, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT p.account_id,a.name,p.id,p.pelican_config->>'caliber',COALESCE(s.score,0),COALESCE(s.grade,''),COALESCE(s.dog_rate,0),COALESCE(s.dog_valid_samples,0),COALESCE(s.ciallo_verdict,''),s.ciallo_at,COALESCE(s.avg_latency_ms,0),COALESCE(s.success_rate,0),COALESCE(s.score_history,'[]'),COALESCE(s.deep_history,'[]'),s.updated_at,
 COALESCE(p.running_until>NOW(),false) OR COALESCE(p.pelican_config->>'_manual_quality_run'='true',false),p.model_id,
 COALESCE((SELECT string_agg(g.name, ', ' ORDER BY g.id) FROM account_groups ag JOIN groups g ON g.id=ag.group_id WHERE ag.account_id=p.account_id AND g.deleted_at IS NULL),'')
 FROM scheduled_test_plans p JOIN accounts a ON a.id=p.account_id LEFT JOIN account_probe_states s ON s.plan_id=p.id AND s.caliber='direct_serial'
 WHERE p.pelican_config->>'probe_monitor'='true' AND p.pelican_config->>'caliber'='direct_serial' AND a.deleted_at IS NULL AND ($1::bigint=0 OR p.id=$1) ORDER BY p.account_id`, planID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	states := []service.ProbeState{}
	for rows.Next() {
		var state service.ProbeState
		var history, deep []byte
		if err = rows.Scan(&state.AccountID, &state.AccountName, &state.PlanID, &state.Caliber, &state.Score, &state.Grade, &state.DogRate, &state.DogValidSamples, &state.CialloVerdict, &state.CialloAt, &state.AvgLatencyMS, &state.SuccessRate, &history, &deep, &state.UpdatedAt, &state.Busy, &state.ModelID, &state.GroupNames); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(history, &state.ScoreHistory); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(deep, &state.DeepHistory); err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, rows.Err()
}

func (r *scheduledTestPlanRepository) SaveProbeState(ctx context.Context, state *service.ProbeState) error {
	history, err := json.Marshal(state.ScoreHistory)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE account_probe_states SET score=$2,grade=$3,dog_rate=$4,dog_valid_samples=$5,ciallo_verdict=$6,ciallo_at=$7,avg_latency_ms=$8,success_rate=$9,score_history=$10,updated_at=$11 WHERE plan_id=$1 AND caliber='direct_serial'`, state.PlanID, state.Score, state.Grade, state.DogRate, state.DogValidSamples, state.CialloVerdict, state.CialloAt, state.AvgLatencyMS, state.SuccessRate, history, state.UpdatedAt)
	return err
}

func (r *scheduledTestPlanRepository) SaveProbeDeep(ctx context.Context, planID int64, result service.ProbeDeepResult) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE account_probe_states SET last_deep_at=$2,last_deep_verdict=$3,last_deep_score=$4,last_deep_reason=$5,
 deep_history=(jsonb_build_array($6::jsonb) || deep_history) - 20 WHERE plan_id=$1 AND caliber='direct_serial'`, planID, result.At, result.Verdict, result.Score, result.Reason, data)
	return err
}
