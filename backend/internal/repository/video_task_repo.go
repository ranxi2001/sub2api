package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

type videoTaskRepository struct{ db *sql.DB }

func NewVideoTaskRepository(db *sql.DB) service.VideoTaskRepository {
	return &videoTaskRepository{db: db}
}

func (r *videoTaskRepository) Create(ctx context.Context, task *service.VideoTask) error {
	return insertVideoTask(ctx, r.db, task)
}

func insertVideoTask(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, task *service.VideoTask) error {
	if task == nil || task.UserID <= 0 || task.APIKeyID <= 0 || task.TaskID == "" {
		return errors.New("invalid video task owner")
	}
	// Retried observation writes never replace ownership, original creation time
	// or request metadata. This does not initiate or retry upstream generation.
	_, err := db.ExecContext(ctx, `INSERT INTO video_tasks
		(id,user_id,api_key_id,account_id,task_id,model,protocol,endpoint,status,prompt_summary,
		 requested_resolution,requested_duration_seconds,created_at,group_id,platform)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'submitted',$9,$10,$11,$12,$13,$14)
		ON CONFLICT (user_id,api_key_id,task_id) DO NOTHING`, task.ID, task.UserID, task.APIKeyID, task.AccountID,
		task.TaskID, task.Model, task.Protocol, task.Endpoint, task.PromptSummary,
		task.RequestedResolution, task.RequestedDurationSeconds, task.CreatedAt, task.GroupID, task.Platform)
	return err
}

const videoTaskSafeKeyName = `COALESCE(CASE WHEN k.key<>'' THEN replace(k.name,k.key,'[redacted]') ELSE k.name END,'')`
const videoTaskColumns = `t.id,t.user_id,t.api_key_id,t.account_id,t.task_id,t.model,t.protocol,t.endpoint,
	t.status,t.prompt_summary,t.requested_resolution,t.requested_duration_seconds,t.created_at,` + videoTaskSafeKeyName + `,
	t.refreshed_at,t.completed_at,t.refresh_error,t.outputs,t.output_count,t.observed_resolution,t.video_duration_seconds,
	q.wallet_debit::text,t.group_id,t.platform,COALESCE(v.state,''),
	v.amount::text,
	CASE WHEN v.state='refunded' THEN v.amount END::text`
const videoTaskFrom = ` FROM video_tasks t LEFT JOIN api_keys k ON k.id=t.api_key_id AND k.user_id=t.user_id
	LEFT JOIN video_precharges v ON v.task_uuid=t.id AND v.user_id=t.user_id AND v.api_key_id=t.api_key_id
	LEFT JOIN usage_billing_quotes q ON q.api_key_id=t.api_key_id AND q.debited_user_id=t.user_id AND q.wallet_debit>0
	AND q.request_id=CASE WHEN t.task_id LIKE 'grok-video:%' THEN t.task_id ELSE 'grok-video:'||t.task_id END`

func scanVideoTask(row interface{ Scan(...any) error }) (*service.VideoTask, error) {
	task := service.VideoTask{SettlementStatus: "unknown", RefundStatus: "unknown"}
	var state string
	var outputs []byte
	err := row.Scan(&task.ID, &task.UserID, &task.APIKeyID, &task.AccountID, &task.TaskID, &task.Model,
		&task.Protocol, &task.Endpoint, &task.Status, &task.PromptSummary, &task.RequestedResolution,
		&task.RequestedDurationSeconds, &task.CreatedAt, &task.APIKeyName, &task.RefreshedAt, &task.FirstObservedTerminalAt,
		&task.RefreshError, &outputs, &task.OutputCount, &task.Resolution, &task.VideoDurationSeconds, &task.ActualCost, &task.GroupID, &task.Platform, &state, &task.PrechargedAmount, &task.RefundAmount)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(outputs, &task.Outputs); err != nil {
		return nil, err
	}
	task.DisplayTaskID = "video_" + task.ID
	task.Model = service.VideoTaskPublicText(task.Model)
	task.APIKeyName = service.VideoTaskPublicText(task.APIKeyName)
	if task.PromptSummary != nil {
		summary := service.VideoTaskPublicText(*task.PromptSummary)
		task.PromptSummary = &summary
	}
	if task.ActualCost != nil {
		task.SettlementStatus = "settled"
	}
	switch state {
	case "reserved", "sending", "submitted":
		task.SettlementStatus = "precharged"
	case "review":
		task.SettlementStatus = "review"
	case "capture":
		task.SettlementStatus = "settling"
	case "refund":
		task.SettlementStatus = "precharged"
		task.RefundStatus = "pending"
	case "refunded":
		task.SettlementStatus = "released"
		task.RefundStatus = "refunded"
	case "settled":
		task.SettlementStatus = "settled"
	}
	// The legacy completed_at column records our first terminal observation,
	// not provider completion. No supported receipt currently supplies verified
	// generation timing, so GenerationDurationMS stays nil, including old rows.
	task.CreatedAt = task.CreatedAt.UTC()
	return &task, err
}

func (r *videoTaskRepository) Get(ctx context.Context, owner int64, id string) (*service.VideoTask, error) {
	if owner <= 0 {
		return nil, errors.New("invalid video task owner")
	}
	task, err := scanVideoTask(r.db.QueryRowContext(ctx, "SELECT "+videoTaskColumns+videoTaskFrom+
		" WHERE t.user_id=$1 AND t.id=$2", owner, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return task, err
}

func (r *videoTaskRepository) List(ctx context.Context, f service.VideoTaskFilter) ([]service.VideoTask, int64, error) {
	if f.UserID <= 0 || f.Page < 1 || f.Page > 10000 || f.PageSize < 1 || f.PageSize > 100 {
		return nil, 0, errors.New("invalid video task page or owner")
	}
	args := []any{f.UserID}
	where := []string{"t.user_id=$1"}
	add := func(clause string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	if f.APIKeyID > 0 {
		add("t.api_key_id=$%d", f.APIKeyID)
	}
	if f.TaskID != "" {
		raw, ok := strings.CutPrefix(f.TaskID, "video_")
		id, err := uuid.Parse(raw)
		if !ok || err != nil || id.String() != raw {
			return []service.VideoTask{}, 0, nil
		}
		add("t.id=$%d", id.String())
	}
	if f.Model != "" {
		add("t.model=$%d", f.Model)
	}
	if f.Status != "" {
		add("t.status=$%d", f.Status)
	}
	if f.CreatedAfter != nil {
		add("t.created_at >= $%d", *f.CreatedAfter)
	}
	if f.CreatedBefore != nil {
		add("t.created_at < $%d", *f.CreatedBefore)
	}
	predicate := " WHERE " + strings.Join(where, " AND ")
	var total int64
	if err := r.db.QueryRowContext(ctx, "SELECT count(*) FROM video_tasks t"+predicate, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := r.db.QueryContext(ctx, "SELECT "+videoTaskColumns+videoTaskFrom+predicate+
		fmt.Sprintf(" ORDER BY t.created_at DESC,t.id DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]service.VideoTask, 0, f.PageSize)
	for rows.Next() {
		task, err := scanVideoTask(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, *task)
	}
	return items, total, rows.Err()
}

func (r *videoTaskRepository) BeginRefresh(ctx context.Context, owner int64, id string) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE video_tasks SET refresh_requested_at=NOW()
		WHERE user_id=$1 AND id=$2 AND (refresh_requested_at IS NULL OR refresh_requested_at<NOW()-INTERVAL '10 seconds')`, owner, id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (r *videoTaskRepository) SaveReceipt(ctx context.Context, owner int64, id string, receipt *service.VideoTaskReceipt, code string) error {
	if receipt == nil {
		_, err := r.db.ExecContext(ctx, `UPDATE video_tasks SET refreshed_at=NOW(),refresh_error=$3 WHERE user_id=$1 AND id=$2`, owner, id, code)
		return err
	}
	// JSON tags exclude transient media sources. Terminal state cannot regress.
	// completed_at is only the first-observed timestamp, never duration evidence.
	outputs, err := json.Marshal(receipt.Outputs)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE video_tasks SET status=$3,outputs=$4::jsonb,output_count=$5,
		observed_resolution=$6,video_duration_seconds=$7,refreshed_at=NOW(),refresh_error='',
		completed_at=CASE WHEN $3 IN ('completed','failed','cancelled') THEN COALESCE(completed_at,NOW()) ELSE completed_at END
		WHERE user_id=$1 AND id=$2 AND (status NOT IN ('completed','failed','cancelled') OR status=$3)`,
		owner, id, receipt.Status, string(outputs), receipt.OutputCount, receipt.Resolution, receipt.DurationSeconds)
	return err
}

func (r *videoTaskRepository) KeyOptions(ctx context.Context, owner int64) ([]service.VideoTaskKeyOption, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT t.api_key_id,`+videoTaskSafeKeyName+`
		FROM video_tasks t LEFT JOIN api_keys k ON k.id=t.api_key_id AND k.user_id=t.user_id
		WHERE t.user_id=$1 ORDER BY t.api_key_id LIMIT 200`, owner)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []service.VideoTaskKeyOption{}
	for rows.Next() {
		var v service.VideoTaskKeyOption
		if err := rows.Scan(&v.ID, &v.Name); err != nil {
			return nil, err
		}
		v.Name = service.VideoTaskPublicText(v.Name)
		items = append(items, v)
	}
	return items, rows.Err()
}
