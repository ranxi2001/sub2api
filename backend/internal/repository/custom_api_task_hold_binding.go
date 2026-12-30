package repository

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const (
	customTaskHeldRunning      = "held_running"
	customTaskHeldSucceeded    = "held_succeeded"
	customTaskPendingStatesSQL = `('running','succeeded','held_running','held_succeeded')`
)

// Old binaries only advance running/succeeded rows. Give SQL-owned holds
// distinct states until the new worker refunds them or settles their charge.
func customTaskStorageState(state, holdID string) string {
	if holdID != "" {
		switch state {
		case service.CustomTaskRunning:
			return customTaskHeldRunning
		case service.CustomTaskSucceeded:
			return customTaskHeldSucceeded
		}
	}
	return state
}

func customTaskServiceState(state string) string {
	switch state {
	case customTaskHeldRunning:
		return service.CustomTaskRunning
	case customTaskHeldSucceeded:
		return service.CustomTaskSucceeded
	default:
		return state
	}
}

func (r *customAPITaskRepository) createWithTaskHold(ctx context.Context, task *service.CustomAPITask, data []byte, checkAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	task.ID = 0
	if err := insertCustomAPITask(ctx, tx, task, data, checkAt); err != nil {
		if errors.Is(err, service.ErrCustomAPITaskExists) {
			// Only the same admission can recover an ID after a lost commit
			// response. A conflicting upstream ID cannot claim the task.
			lookupErr := tx.QueryRowContext(ctx, `SELECT t.id FROM custom_api_tasks t
				JOIN custom_api_task_holds h ON h.task_id=t.id AND h.id=$6
				WHERE t.api=$1 AND t.account_id=$2 AND t.task_id=$3 AND t.user_id=$4 AND t.api_key_id=$5`,
				task.API, task.AccountID, task.TaskID, task.UserID, task.APIKeyID, task.Data.HoldID).Scan(&task.ID)
			if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
				return lookupErr
			}
		}
		return err
	}
	var bound int64
	err = tx.QueryRowContext(ctx, `UPDATE custom_api_task_holds SET task_id=$2 WHERE id=$1 AND state='held' AND task_id IS NULL
		AND expires_at>clock_timestamp() AND user_id=$3 AND api_key_id=$4 AND group_id IS NOT DISTINCT FROM $5
		AND subscription_id IS NOT DISTINCT FROM NULLIF($6::bigint,0) RETURNING task_id`,
		task.Data.HoldID, task.ID, task.UserID, task.APIKeyID, task.GroupID, task.Data.SubscriptionID).Scan(&bound)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrUsageBillingRequestConflict
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *customAPITaskRepository) finishWithTaskHold(ctx context.Context, id int64, state, message, holdID string, data []byte, retryAt time.Time) (bool, error) {
	switch state {
	case service.CustomTaskFailed, service.CustomTaskUnpriced, service.CustomTaskExpired:
	default:
		return false, service.ErrUsageBillingRequestConflict
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	changed, err := finishRunningCustomAPITask(ctx, tx, id, state, message, holdID, data, retryAt)
	if err != nil || !changed {
		return false, err
	}
	h, err := readCustomTaskHold(ctx, tx, holdID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, service.ErrUsageBillingRequestConflict
	}
	if err != nil {
		return false, err
	}
	if h.taskID == nil || *h.taskID != id || h.state != "held" {
		return false, service.ErrUsageBillingRequestConflict
	}
	if err := finishCustomTaskHold(ctx, tx, h, "released"); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func captureCustomTaskHold(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, usage *service.UsageLog) error {
	if cmd.CustomTaskHoldID == "" {
		return rejectBoundCustomTaskWithoutHold(ctx, tx, cmd)
	}
	if usage == nil || !validTaskHoldCharge(cmd.BalanceCost) || !validTaskHoldCharge(cmd.SubscriptionCost) {
		return service.ErrUsageBillingRequestConflict
	}
	// Lock the task before its hold, like Finish. The accounting request ID
	// is derived from this stored task, never from a caller-supplied task ID.
	var task service.CustomAPITask
	var jsonHoldID string
	err := tx.QueryRowContext(ctx, `SELECT t.id,t.api,t.user_id,t.api_key_id,t.group_id,t.account_id,t.state,coalesce(t.data->>'hold_id','')
		FROM custom_api_tasks t JOIN custom_api_task_holds h ON h.task_id=t.id WHERE h.id=$1 FOR UPDATE OF t`,
		cmd.CustomTaskHoldID).Scan(&task.ID, &task.API, &task.UserID, &task.APIKeyID, &task.GroupID, &task.AccountID, &task.State, &jsonHoldID)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrUsageBillingRequestConflict
	}
	if err != nil {
		return err
	}
	if task.State != customTaskHeldSucceeded || task.BillingRequestID() != cmd.RequestID || jsonHoldID != cmd.CustomTaskHoldID ||
		task.UserID != cmd.UserID || task.APIKeyID != cmd.APIKeyID || task.AccountID != cmd.AccountID || !sameTaskHoldID(task.GroupID, usage.GroupID) {
		return service.ErrUsageBillingRequestConflict
	}
	h, err := readCustomTaskHold(ctx, tx, cmd.CustomTaskHoldID)
	if err != nil {
		return err
	}
	if h.state != "held" || h.taskID == nil || *h.taskID != task.ID || h.UserID != cmd.UserID || h.APIKeyID != cmd.APIKeyID ||
		!sameTaskHoldID(h.GroupID, task.GroupID) || !sameTaskHoldID(h.TeamID, cmd.TeamID) || !sameTaskHoldID(h.SubscriptionID, cmd.SubscriptionID) ||
		!sameTaskHoldID(h.SubscriptionID, usage.SubscriptionID) || h.SubscriptionID != nil && cmd.BalanceCost != 0 ||
		h.SubscriptionID == nil && cmd.SubscriptionCost != 0 {
		return service.ErrUsageBillingRequestConflict
	}
	if err := finishCustomTaskHold(ctx, tx, h, "captured"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE custom_api_tasks SET state=$2,error='' WHERE id=$1`, task.ID, service.CustomTaskSettled)
	return err
}

// Legacy custom tasks can be delivered by the usual writers. A task bound to
// a durable hold must always use the atomic settlement transaction instead.
func rejectBoundCustomTaskWithoutHold(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand) error {
	if !strings.HasPrefix(cmd.RequestID, "custom-api:") {
		return nil
	}
	api, idText, ok := strings.Cut(cmd.RequestID[len("custom-api:"):], ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || err != nil || id <= 0 {
		return nil
	}
	var exists bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM custom_api_tasks t JOIN custom_api_task_holds h ON h.task_id=t.id
		WHERE t.id=$1 AND t.api=$2 AND t.api_key_id=$3)`, id, api, cmd.APIKeyID).Scan(&exists)
	if err == nil && exists {
		return service.ErrUsageBillingRequestConflict
	}
	return err
}
