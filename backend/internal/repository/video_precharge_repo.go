package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.VideoPrechargeRepository = (*videoTaskRepository)(nil)

func validateVideoEvent(v *service.VideoPrecharge) error {
	if v == nil {
		return service.ErrUsageBillingRequestConflict
	}
	c, t, u := &v.Event.Command, &v.Task, &v.Event.Usage
	if t.UserID <= 0 || t.APIKeyID <= 0 || t.AccountID <= 0 || !service.IsOpenAIVideoTaskID(t.TaskID) || c.UserID != t.UserID || c.APIKeyID != t.APIKeyID || c.AccountID != t.AccountID || c.RequestFingerprint == "" || u.VideoCount != 1 || v.Amount != u.ActualCost || math.IsInf(v.Amount, 0) || v.Amount < 0 || v.Amount != service.QuantizeUsageBillingAmount(v.Amount) || c.FundingLeaseID != "" {
		return service.ErrUsageBillingRequestConflict
	}
	if c.SubscriptionID != nil {
		if c.SubscriptionCost != v.Amount || c.BalanceCost != 0 || c.TeamID != nil || t.GroupID == nil {
			return service.ErrUsageBillingRequestConflict
		}
	} else if c.BalanceCost != v.Amount || c.SubscriptionCost != 0 {
		return service.ErrUsageBillingRequestConflict
	}
	return validateUsageBillingEvent(&v.Event, service.UsageBillingEventKey{RequestID: service.StableGrokVideoBillingRequestID(t.TaskID), APIKeyID: t.APIKeyID}, c.RequestFingerprint)
}

// ReserveVideo commits the intent and the funding change together. A duplicate
// is never permission to send another POST, even if the first reply was lost.
func (r *videoTaskRepository) ReserveVideo(ctx context.Context, v *service.VideoPrecharge, idem string) error {
	if err := validateVideoEvent(v); err != nil {
		return err
	}
	raw, err := json.Marshal(v.Event)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	t := &v.Task
	// video_tasks has an owner FK. Take the wallet lock before acquiring
	// its FK key-share lock, rather than upgrading it against another POST.
	if v.Event.Command.SubscriptionID == nil && v.Event.Command.TeamID == nil {
		var owner int64
		if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR NO KEY UPDATE`, t.UserID).Scan(&owner); err != nil {
			return err
		}
	}
	if err = insertVideoTask(ctx, tx, t); err != nil {
		return err
	}
	var id string
	err = tx.QueryRowContext(ctx, `INSERT INTO video_precharges(task_uuid,user_id,api_key_id,idempotency_hash,state,amount,event,due_at)
 VALUES($1,$2,$3,NULLIF($4,''),'reserved',$5,$6::jsonb,now()+interval '5 minutes') ON CONFLICT DO NOTHING RETURNING task_uuid`, t.ID, t.UserID, t.APIKeyID, idem, v.Amount, string(raw)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrVideoDuplicate
	}
	if err != nil {
		return err
	}
	if lease := service.TeamRequestFromContext(ctx); lease.Personal() && v.Event.Command.TeamID == nil {
		// The hold and lease handoff must commit together, even on a lost
		// response. A rollback restores the original reservation.
		if _, err = tx.ExecContext(ctx, "DELETE FROM personal_transfer_leases WHERE id=$1 AND user_id=$2", lease.LeaseID(), t.UserID); err != nil {
			return err
		}
	}
	if err = reserveVideoFunds(ctx, tx, v); err != nil {
		return err
	}
	if err = checkVideoKey(ctx, tx, v); err != nil {
		return err
	}
	if err = reserveVideoPlatformQuota(ctx, tx, v); err != nil {
		return err
	}
	return tx.Commit()
}

// Increment the existing quota projection under its normal writer lock. If
// this would cross a cap, rolling back the short transaction undoes the hold.
func reserveVideoPlatformQuota(ctx context.Context, tx *sql.Tx, v *service.VideoPrecharge) error {
	c := &v.Event.Command
	if c.PlatformQuotaCost <= 0 {
		return nil
	}
	if err := incrementUsageBillingPlatformQuota(ctx, tx, c); err != nil {
		return err
	}
	var daily, weekly, monthly bool
	err := tx.QueryRowContext(ctx, `UPDATE video_precharges v SET platform_quota_id=q.id,
 platform_windows=ARRAY[CASE WHEN q.daily_window_start<=$3 THEN q.daily_window_start END,
 CASE WHEN q.weekly_window_start<=$3 THEN q.weekly_window_start END, CASE WHEN q.monthly_window_start<=$3 THEN q.monthly_window_start END]
 FROM usage_platform_quota_effective q WHERE v.task_uuid=$1 AND q.user_id=v.user_id AND q.platform=$2 AND q.deleted_at IS NULL
 AND (q.daily_limit_usd IS NOT NULL OR q.weekly_limit_usd IS NOT NULL OR q.monthly_limit_usd IS NOT NULL)
 RETURNING coalesce(q.daily_usage_usd>q.daily_limit_usd,false),coalesce(q.weekly_usage_usd>q.weekly_limit_usd,false),coalesce(q.monthly_usage_usd>q.monthly_limit_usd,false)`, v.Task.ID, c.PlatformQuotaPlatform, c.PlatformUsageAt).Scan(&daily, &weekly, &monthly)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	case daily:
		return service.ErrUserPlatformDailyQuotaExhausted
	case weekly:
		return service.ErrUserPlatformWeeklyQuotaExhausted
	case monthly:
		return service.ErrUserPlatformMonthlyQuotaExhausted
	default:
		return nil
	}
}

func checkVideoKey(ctx context.Context, tx *sql.Tx, v *service.VideoPrecharge) error {
	c := &v.Event.Command
	var keyID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM api_keys WHERE id=$1 AND user_id=$2 AND team_id IS NOT DISTINCT FROM $3::bigint AND deleted_at IS NULL AND status='active' AND (expires_at IS NULL OR expires_at>now()) FOR NO KEY UPDATE`, c.APIKeyID, c.UserID, c.TeamID).Scan(&keyID)
	if err != nil {
		return err
	}
	if lease := service.TeamRequestFromContext(ctx); lease.Personal() {
		if _, err = tx.ExecContext(ctx, "UPDATE personal_transfer_leases SET quota_transferred=true WHERE id=$1 AND origin_api_key_id=$2", lease.LeaseID(), keyID); err != nil {
			return err
		}
	}
	// Charge key caps at admission so non-video requests also see the hold.
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT (quota<=0 OR quota_committed_and_held(id,quota_reset_epoch,quota_used)+$2<=quota)
 AND (rate_limit_5h<=0 OR $2+CASE WHEN window_5h_start+interval '5 hours'<=now() THEN 0 ELSE usage_5h END<=rate_limit_5h)
 AND (rate_limit_1d<=0 OR $2+CASE WHEN window_1d_start IS NULL OR window_1d_start < `+apiKeyDaySQL+` THEN 0 ELSE usage_1d END<=rate_limit_1d)
 AND (rate_limit_7d<=0 OR $2+CASE WHEN window_7d_start+interval '7 days'<=now() THEN 0 ELSE usage_7d END<=rate_limit_7d)
 FROM api_keys WHERE id=$1`, keyID, v.Amount).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return service.ErrAPIKeyQuotaExhausted
	}
	if c.APIKeyQuotaCost > 0 {
		if err = enqueueAPIKeyQuotaDelta(ctx, tx, keyID, c.APIKeyQuotaCost, "video:hold:"+v.Task.ID, "video_precharge", c.QuotaEpoch); err != nil {
			return err
		}
	}
	if c.APIKeyRateLimitCost > 0 {
		if err = incrementUsageBillingAPIKeyRateLimit(ctx, tx, keyID, c.APIKeyRateLimitCost); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE video_precharges SET key_windows=ARRAY[k.window_5h_start,k.window_1d_start,k.window_7d_start] FROM api_keys k WHERE k.id=$1 AND task_uuid=$2`, keyID, v.Task.ID)
	}
	return err
}

// Reuse the owned-money primitives and their pooled-wallet fencing. The
// video namespace cannot collide with generated image batch identifiers.
func videoMoney(ctx context.Context, tx *sql.Tx, v *service.VideoPrecharge, op string) error {
	c := &v.Event.Command
	h := &service.BatchImageBalanceHoldCommand{BatchID: "video:" + v.Task.ID, MonetaryVersion: 2, HoldAmount: v.Amount, UserID: c.UserID, APIKeyID: c.APIKeyID, TeamID: c.TeamID, RequestPayloadHash: c.RequestFingerprint}
	apply := reserveUsageBillingBatchImageBalance
	switch op {
	case "hold":
		h.RequestID = service.BatchImageHoldRequestID(h.BatchID)
	case "release":
		h.RequestID = service.BatchImageReleaseRequestID(h.BatchID)
		apply = releaseUsageBillingBatchImageBalance
	case "capture":
		h.RequestID = service.BatchImageCaptureRequestID(h.BatchID)
		apply = captureUsageBillingBatchImageBalance
		h.ActualAmount = v.Amount
	default:
		return service.ErrUsageBillingRequestConflict
	}
	h.Normalize()
	repo := &usageBillingRepository{}
	claimed, err := repo.claimUsageBillingRequest(ctx, tx, h.RequestID, h.APIKeyID, h.RequestFingerprint)
	if err != nil {
		return err
	}
	if !claimed {
		return service.ErrUsageBillingRequestConflict
	}
	if h.TeamID != nil {
		_, err = applyTeamBatchImageMoney(ctx, tx, h, op)
	} else {
		_, err = applyOwnedBatchImageMoney(ctx, tx, h, op, apply)
	}
	if errors.Is(err, service.ErrBatchImageInsufficientBalance) || errors.Is(err, service.ErrTeamInsufficientBalance) {
		return service.ErrInsufficientBalance
	}
	return err
}

func reserveVideoFunds(ctx context.Context, tx *sql.Tx, v *service.VideoPrecharge) error {
	c := &v.Event.Command
	if c.SubscriptionID == nil {
		return videoMoney(ctx, tx, v, "hold")
	}
	var ok bool
	err := tx.QueryRowContext(ctx, `WITH charged AS (
 UPDATE user_subscriptions s SET daily_usage_usd=daily_usage_usd+$1, weekly_usage_usd=weekly_usage_usd+$1, monthly_usage_usd=monthly_usage_usd+$1,updated_at=now()
 FROM groups g WHERE s.id=$2 AND s.user_id=$3 AND s.group_id=$4 AND g.id=s.group_id AND g.deleted_at IS NULL AND s.deleted_at IS NULL AND s.status='active' AND s.expires_at>now()
 AND (coalesce(g.daily_limit_usd,0)<=0 OR s.daily_usage_usd+$1<=g.daily_limit_usd)
 AND (coalesce(g.weekly_limit_usd,0)<=0 OR s.weekly_usage_usd+$1<=g.weekly_limit_usd)
 AND (coalesce(g.monthly_limit_usd,0)<=0 OR s.monthly_usage_usd+$1<=g.monthly_limit_usd)
 RETURNING ARRAY[s.daily_window_start,s.weekly_window_start,s.monthly_window_start] AS windows)
 UPDATE video_precharges SET subscription_windows=charged.windows FROM charged WHERE task_uuid=$5 RETURNING true`, v.Amount, c.SubscriptionID, c.UserID, v.Task.GroupID, v.Task.ID).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrAPIKeyQuotaExhausted
	}
	return err
}

// Only a live owner can leave reserved. A worker may refund an abandoned
// reservation; the conditional update then prevents its POST from being sent.
func (r *videoTaskRepository) BeginVideoDispatch(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE video_precharges SET state='sending',due_at=now()+interval '5 minutes',updated_at=now() WHERE task_uuid=$1 AND state='reserved'`, id)
	return subsiteAffected(res, err)
}

func (r *videoTaskRepository) AcceptVideo(ctx context.Context, id, upstream string) error {
	if upstream == "" {
		return service.ErrUsageBillingRequestConflict
	}
	res, err := r.db.ExecContext(ctx, `UPDATE video_precharges SET upstream_id=$2,state='submitted',updated_at=now(),due_at=now()+interval '10 seconds' WHERE task_uuid=$1 AND (state IN ('sending','review') OR (state='submitted' AND upstream_id=$2)) AND (upstream_id IS NULL OR upstream_id=$2)`, id, upstream)
	return subsiteAffected(res, err)
}

const videoChargeColumns = `SELECT t.id,t.task_id,t.user_id,t.api_key_id,t.account_id,t.group_id,t.platform,t.protocol,t.created_at,v.amount,v.state,coalesce(v.upstream_id,''),v.event,v.cache_dirty FROM video_tasks t JOIN `
const videoChargeJoin = ` v ON t.id=v.task_uuid AND t.user_id=v.user_id AND t.api_key_id=v.api_key_id `
const videoChargeSelect = videoChargeColumns + "video_precharges" + videoChargeJoin
const videoChargeQueryLeased = videoChargeColumns + "leased" + videoChargeJoin

func scanVideoCharge(row *sql.Row) (*service.VideoPrecharge, error) {
	v := &service.VideoPrecharge{}
	t := &v.Task
	var raw []byte
	err := row.Scan(&t.ID, &t.TaskID, &t.UserID, &t.APIKeyID, &t.AccountID, &t.GroupID, &t.Platform, &t.Protocol, &t.CreatedAt, &v.Amount, &v.State, &v.UpstreamID, &raw, &v.CacheDirty)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &v.Event); err != nil {
		return nil, err
	}
	return v, validateVideoEvent(v)
}
func (r *videoTaskRepository) FindVideo(ctx context.Context, user, key int64, task string) (*service.VideoPrecharge, error) {
	return scanVideoCharge(r.db.QueryRowContext(ctx, videoChargeSelect+`WHERE t.user_id=$1 AND t.api_key_id=$2 AND t.task_id=$3`, user, key, task))
}

func (r *videoTaskRepository) SaveVideoReceipt(ctx context.Context, id string, receipt *service.VideoTaskReceipt) error {
	if receipt == nil {
		return nil
	}
	outputs, err := json.Marshal(receipt.Outputs)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE video_tasks SET status=$2,outputs=$3::jsonb,output_count=$4,
		observed_resolution=$5,video_duration_seconds=$6,refreshed_at=now(),refresh_error='',
		completed_at=CASE WHEN $2 IN ('completed','failed','cancelled') THEN coalesce(completed_at,now()) ELSE completed_at END
		WHERE id=$1 AND (status NOT IN ('completed','failed','cancelled') OR status=$2)`,
		id, receipt.Status, string(outputs), receipt.OutputCount, receipt.Resolution, receipt.DurationSeconds)
	return err
}

// Record the immutable terminal decision before doing potentially retryable SQL.
func (r *videoTaskRepository) ObserveVideo(ctx context.Context, id, outcome string) error {
	var next string
	switch outcome {
	case "completed":
		next = "capture"
	case "failed", "rejected":
		next = "refund"
	case "unknown":
		next = "review"
	default:
		return service.ErrUsageBillingRequestConflict
	}
	_, err := r.db.ExecContext(ctx, `UPDATE video_precharges SET state=$2,attempts=0,due_at=now(),updated_at=now()
 WHERE task_uuid=$1 AND ((state='submitted' AND $3 IN ('completed','failed')) OR
 (state IN ('reserved','sending','review') AND upstream_id IS NULL AND $3 IN ('rejected','unknown')))`, id, next, outcome)
	return err
}

func (r *videoTaskRepository) ClaimDueVideo(ctx context.Context) (*service.VideoPrecharge, error) {
	return scanVideoCharge(r.db.QueryRowContext(ctx, `WITH due AS (SELECT task_uuid FROM video_precharges
 WHERE (state IN ('reserved','sending','submitted','capture','refund') OR cache_dirty) AND due_at<=now()
 ORDER BY due_at,task_uuid LIMIT 1 FOR UPDATE SKIP LOCKED), leased AS (
 UPDATE video_precharges p SET attempts=p.attempts+1,due_at=now()+interval '30 seconds' * LEAST(20,p.attempts+1),
 state=CASE p.state WHEN 'reserved' THEN 'refund' WHEN 'sending' THEN 'review' ELSE p.state END
 FROM due WHERE p.task_uuid=due.task_uuid RETURNING p.*) `+videoChargeQueryLeased))
}

func (r *videoTaskRepository) AckVideoCache(ctx context.Context, id, state string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE video_precharges SET cache_dirty=false WHERE task_uuid=$1 AND state=$2 AND cache_dirty`, id, state)
	return err
}

func (r *videoTaskRepository) FinalizeVideo(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	v, err := scanVideoCharge(tx.QueryRowContext(ctx, videoChargeSelect+`WHERE t.id=$1 FOR UPDATE OF v`, id))
	if err != nil {
		return err
	}
	if v == nil {
		return service.ErrUsageBillingRequestConflict
	}
	state, status := "refunded", "failed"
	switch v.State {
	case "capture":
		state, status = "settled", "completed"
		err = captureVideo(ctx, tx, v)
	case "refund":
		err = refundVideo(ctx, tx, v)
	case "settled", "refunded":
		return nil
	default:
		return service.ErrUsageBillingRequestConflict
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE video_precharges SET state=$2,cache_dirty=true,attempts=0,due_at=now(),final_at=now(),updated_at=now() WHERE task_uuid=$1`, id, state); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE video_tasks SET status=$2,completed_at=coalesce(completed_at,now()),refreshed_at=now(),refresh_error='' WHERE id=$1`, id, status); err != nil {
		return err
	}
	return tx.Commit()
}

func refundVideo(ctx context.Context, tx *sql.Tx, v *service.VideoPrecharge) error {
	c := &v.Event.Command
	// Take the same funding -> key -> platform lock order as reservation.
	if err := releaseVideoFunds(ctx, tx, v); err != nil {
		return err
	}
	if c.APIKeyQuotaCost > 0 {
		if err := refundQuota(ctx, tx, c.APIKeyID, c.APIKeyQuotaCost, "video:hold:"+v.Task.ID, "video:refund:"+v.Task.ID); err != nil {
			return err
		}
	}
	if c.APIKeyRateLimitCost > 0 {
		_, err := tx.ExecContext(ctx, `UPDATE api_keys k SET
 usage_5h=CASE WHEN k.window_5h_start=p.key_windows[1] THEN greatest(0,k.usage_5h-$2) ELSE k.usage_5h END,
 usage_1d=CASE WHEN k.window_1d_start=p.key_windows[2] THEN greatest(0,k.usage_1d-$2) ELSE k.usage_1d END,
 usage_7d=CASE WHEN k.window_7d_start=p.key_windows[3] THEN greatest(0,k.usage_7d-$2) ELSE k.usage_7d END,updated_at=now()
 FROM video_precharges p WHERE p.task_uuid=$1 AND k.id=p.api_key_id AND k.user_id=p.user_id`, v.Task.ID, c.APIKeyRateLimitCost)
		if err != nil {
			return err
		}
	}
	if c.PlatformQuotaCost > 0 {
		_, err := tx.ExecContext(ctx, `UPDATE usage_platform_quota_totals q SET
 daily_usage_usd=CASE WHEN q.daily_window_start=p.platform_windows[1] THEN greatest(0,q.daily_usage_usd-$2) ELSE q.daily_usage_usd END,
 weekly_usage_usd=CASE WHEN q.weekly_window_start=p.platform_windows[2] THEN greatest(0,q.weekly_usage_usd-$2) ELSE q.weekly_usage_usd END,
 monthly_usage_usd=CASE WHEN q.monthly_window_start=p.platform_windows[3] THEN greatest(0,q.monthly_usage_usd-$2) ELSE q.monthly_usage_usd END
 FROM video_precharges p WHERE p.task_uuid=$1 AND p.platform_quota_id=q.quota_id`, v.Task.ID, c.PlatformQuotaCost)
		if err != nil {
			return err
		}
	}
	return nil
}

func releaseVideoFunds(ctx context.Context, tx *sql.Tx, v *service.VideoPrecharge) error {
	c := &v.Event.Command
	if c.SubscriptionID == nil {
		return videoMoney(ctx, tx, v, "release")
	}
	res, err := tx.ExecContext(ctx, `UPDATE user_subscriptions s SET
 daily_usage_usd=CASE WHEN s.daily_window_start IS NOT DISTINCT FROM p.subscription_windows[1] THEN greatest(0,s.daily_usage_usd-p.amount) ELSE s.daily_usage_usd END,
 weekly_usage_usd=CASE WHEN s.weekly_window_start IS NOT DISTINCT FROM p.subscription_windows[2] THEN greatest(0,s.weekly_usage_usd-p.amount) ELSE s.weekly_usage_usd END,
 monthly_usage_usd=CASE WHEN s.monthly_window_start IS NOT DISTINCT FROM p.subscription_windows[3] THEN greatest(0,s.monthly_usage_usd-p.amount) ELSE s.monthly_usage_usd END,
 updated_at=now() FROM video_precharges p WHERE p.task_uuid=$1 AND s.id=$2 AND s.user_id=p.user_id AND s.group_id=$3 AND p.subscription_windows IS NOT NULL`, v.Task.ID, c.SubscriptionID, v.Task.GroupID)
	return subsiteAffected(res, err)
}

func captureVideo(ctx context.Context, tx *sql.Tx, v *service.VideoPrecharge) error {
	repo := &usageBillingRepository{}
	c, u := &v.Event.Command, &v.Event.Usage
	claimed, err := repo.claimUsageBillingKey(ctx, tx, c)
	if err != nil {
		return err
	}
	if !claimed {
		return service.ErrUsageBillingRequestConflict
	}
	if c.SubscriptionID == nil {
		if err = videoMoney(ctx, tx, v, "capture"); err != nil {
			return err
		}
	}
	// Money, team rollups and subscription windows are already accounted for.
	// Only execute the remaining account effects.
	effects := *c
	effects.BalanceCost = 0
	effects.TeamID = nil
	effects.SubscriptionCost = 0
	effects.APIKeyQuotaCost = 0
	effects.APIKeyRateLimitCost = 0
	effects.PlatformQuotaCost = 0
	result := &service.UsageBillingApplyResult{}
	if err = repo.applyUsageBillingEffects(ctx, tx, &effects, result); err != nil {
		return err
	}
	if c.TeamID == nil && c.BalanceCost > 0 {
		if err = advanceAutoCreditAfterDebit(ctx, tx, c, result); err != nil {
			return err
		}
	}
	if err = insertUsageBillingQuote(ctx, tx, c); err != nil {
		return err
	}
	logs := usageLogRepository{sql: tx}
	inserted, err := logs.createSingle(ctx, tx, u)
	if err != nil {
		return err
	}
	if !inserted {
		return service.ErrUsageBillingRequestConflict
	}
	return nil
}
