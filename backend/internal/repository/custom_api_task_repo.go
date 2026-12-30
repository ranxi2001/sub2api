package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/apikey"
	"github.com/Wei-Shaw/sub2api/ent/schema/mixins"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type customAPITaskRepository struct {
	db     *sql.DB
	client *dbent.Client
}

func NewCustomAPITaskRepository(db *sql.DB, client *dbent.Client) service.CustomAPITaskRepository {
	return &customAPITaskRepository{db: db, client: client}
}

const customAPITaskColumns = `t.id,t.api,t.task_id,t.user_id,t.api_key_id,t.group_id,t.account_id,t.model,t.upstream_model,
	t.state,t.error,t.checks,t.data,t.created_at,t.finished_at`

func scanCustomAPITask(row interface{ Scan(...any) error }, extra ...any) (*service.CustomAPITask, error) {
	var task service.CustomAPITask
	var data []byte
	if err := row.Scan(append([]any{&task.ID, &task.API, &task.TaskID, &task.UserID, &task.APIKeyID, &task.GroupID, &task.AccountID,
		&task.Model, &task.UpstreamModel, &task.State, &task.Error, &task.Checks, &data, &task.CreatedAt, &task.FinishedAt}, extra...)...); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &task.Data); err != nil {
		return nil, err
	}
	task.State = customTaskServiceState(task.State)
	task.Meter, task.Result = task.Data.Meter, task.Data.Result
	return &task, nil
}

func scanCustomAPITasks(rows *sql.Rows, err error, withUser bool) ([]service.CustomAPITask, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tasks := []service.CustomAPITask{}
	for rows.Next() {
		var user string
		var extra []any
		if withUser {
			extra = []any{&user}
		}
		task, err := scanCustomAPITask(rows, extra...)
		if err != nil {
			return nil, err
		}
		task.User = user
		tasks = append(tasks, *task)
	}
	return tasks, rows.Err()
}

func (r *customAPITaskRepository) Create(ctx context.Context, task *service.CustomAPITask, checkAt time.Time) error {
	data, err := json.Marshal(task.Data)
	if err != nil {
		return err
	}
	if task.Data.HoldID != "" {
		return r.createWithTaskHold(ctx, task, data, checkAt)
	}
	return insertCustomAPITask(ctx, r.db, task, data, checkAt)
}

func insertCustomAPITask(ctx context.Context, q sqlQueryer, task *service.CustomAPITask, data []byte, checkAt time.Time) error {
	// An upstream can answer a repeated request with the task that it already
	// has. That task keeps its owner and is charged once.
	err := scanSingleRow(ctx, q, `INSERT INTO custom_api_tasks
		(api,task_id,user_id,api_key_id,group_id,account_id,model,upstream_model,state,data,check_at,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (api,account_id,task_id) DO NOTHING RETURNING id`, []any{
		task.API, task.TaskID, task.UserID, task.APIKeyID, task.GroupID, task.AccountID, task.Model, task.UpstreamModel,
		customTaskStorageState(service.CustomTaskRunning, task.Data.HoldID), data, checkAt, task.CreatedAt}, &task.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrCustomAPITaskExists
	}
	return err
}

func (r *customAPITaskRepository) Find(ctx context.Context, api, taskID string, apiKeyID int64) (*service.CustomAPITask, error) {
	task, err := scanCustomAPITask(r.db.QueryRowContext(ctx, `SELECT `+customAPITaskColumns+` FROM custom_api_tasks t
		WHERE t.api=$1 AND t.task_id=$2 AND t.api_key_id=$3 ORDER BY t.id DESC LIMIT 1`, api, taskID, apiKeyID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return task, err
}

func (r *customAPITaskRepository) Finish(ctx context.Context, id int64, state, message string, data service.CustomAPITaskData, retryAt time.Time) (bool, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return false, err
	}
	if data.HoldID != "" && state != service.CustomTaskSucceeded {
		return r.finishWithTaskHold(ctx, id, state, message, data.HoldID, raw, retryAt)
	}
	return finishRunningCustomAPITask(ctx, r.db, id, state, message, data.HoldID, raw, retryAt)
}

func finishRunningCustomAPITask(ctx context.Context, q sqlExecutor, id int64, state, message, holdID string, raw []byte, retryAt time.Time) (bool, error) {
	result, err := q.ExecContext(ctx, `UPDATE custom_api_tasks SET state=$2,error=$3,data=$4,check_at=$5,finished_at=now()
		WHERE id=$1 AND state=$6 AND coalesce(data->>'hold_id','')=$7`,
		id, customTaskStorageState(state, holdID), message, raw, retryAt, customTaskStorageState(service.CustomTaskRunning, holdID), holdID)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

func (r *customAPITaskRepository) Close(ctx context.Context, id int64, state string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE custom_api_tasks SET state=$2,error='' WHERE id=$1 AND state='succeeded'`, id, state)
	return err
}

func (r *customAPITaskRepository) Due(ctx context.Context, lease time.Duration, limit int) ([]service.CustomAPITask, error) {
	rows, err := r.db.QueryContext(ctx, `WITH due AS (
			SELECT id FROM custom_api_tasks WHERE state IN `+customTaskPendingStatesSQL+` AND check_at<=now()
			ORDER BY check_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		UPDATE custom_api_tasks t SET checks=t.checks+1,check_at=now()+$2*interval '1 second' FROM due WHERE t.id=due.id
		RETURNING `+customAPITaskColumns, limit, lease.Seconds())
	return scanCustomAPITasks(rows, err, false)
}

func (r *customAPITaskRepository) Postpone(ctx context.Context, id int64, checkAt time.Time, message string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE custom_api_tasks SET check_at=$2,error=$3 WHERE id=$1 AND state IN `+customTaskPendingStatesSQL, id, checkAt, message)
	return err
}

func (r *customAPITaskRepository) Recent(ctx context.Context, api string, limit int) ([]service.CustomAPITask, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+customAPITaskColumns+`,COALESCE(u.email,'') FROM custom_api_tasks t
		LEFT JOIN users u ON u.id=t.user_id WHERE $1='' OR t.api=$1 ORDER BY t.created_at DESC LIMIT $2`, api, limit)
	return scanCustomAPITasks(rows, err, true)
}

func (r *customAPITaskRepository) Unfinished(ctx context.Context, except []string) (string, error) {
	var api string
	err := r.db.QueryRowContext(ctx, `SELECT api FROM custom_api_tasks
		WHERE state IN `+customTaskPendingStatesSQL+` AND NOT (api = ANY($1)) LIMIT 1`, pq.Array(except)).Scan(&api)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return api, err
}

func (r *customAPITaskRepository) Key(ctx context.Context, id int64) (*service.APIKey, bool, error) {
	ctx = mixins.SkipSoftDelete(ctx)
	entity, err := r.client.APIKey.Query().Where(apikey.IDEQ(id)).WithUser().WithGroup().Only(ctx)
	if dbent.IsNotFound(err) {
		return nil, false, service.ErrAPIKeyNotFound
	}
	if err != nil {
		return nil, false, err
	}
	return apiKeyEntityToService(entity), entity.DeletedAt != nil, nil
}

func (r *customAPITaskRepository) Accounts(ctx context.Context) ([]service.CustomAPIAccount, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,name,status,COALESCE(credentials->>'base_url',''),credentials->'openai_capabilities'
		FROM accounts WHERE deleted_at IS NULL AND platform='openai' AND type='apikey'
		AND credentials->>'openai_capabilities' LIKE '%custom:%' ORDER BY id LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	accounts := []service.CustomAPIAccount{}
	for rows.Next() {
		var account service.CustomAPIAccount
		var raw []byte
		if err := rows.Scan(&account.ID, &account.Name, &account.Status, &account.BaseURL, &raw); err != nil {
			return nil, err
		}
		var capabilities any
		if err := json.Unmarshal(raw, &capabilities); err != nil {
			return nil, err
		}
		account.SetCapabilities(capabilities)
		accounts = append(accounts, account)
	}
	return accounts, rows.Err()
}
