package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type videoTaskRepository struct{ db *sql.DB }

func NewVideoTaskRepository(db *sql.DB) service.VideoTaskRepository {
	return &videoTaskRepository{db: db}
}

func (r *videoTaskRepository) Create(ctx context.Context, task *service.VideoTask) error {
	if task == nil || task.UserID <= 0 || task.APIKeyID <= 0 || task.TaskID == "" {
		return errors.New("invalid video task owner")
	}
	// Retried observation writes never replace ownership, original creation time
	// or request metadata. This does not initiate or retry upstream generation.
	_, err := r.db.ExecContext(ctx, `INSERT INTO video_tasks
		(id,user_id,api_key_id,account_id,task_id,model,protocol,endpoint,status,prompt_summary,
		 requested_resolution,requested_duration_seconds,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'submitted',$9,$10,$11,$12)
		ON CONFLICT (user_id,api_key_id,task_id) DO NOTHING`, task.ID, task.UserID, task.APIKeyID, task.AccountID,
		task.TaskID, task.Model, task.Protocol, task.Endpoint, task.PromptSummary,
		task.RequestedResolution, task.RequestedDurationSeconds, task.CreatedAt)
	return err
}

const videoTaskColumns = `t.id,t.user_id,t.api_key_id,t.account_id,t.task_id,t.model,t.protocol,t.endpoint,
	t.status,t.prompt_summary,t.requested_resolution,t.requested_duration_seconds,t.created_at,COALESCE(k.name,'')`
const videoTaskFrom = ` FROM video_tasks t LEFT JOIN api_keys k ON k.id=t.api_key_id AND k.user_id=t.user_id`

func scanVideoTask(row interface{ Scan(...any) error }) (*service.VideoTask, error) {
	task := service.VideoTask{SettlementStatus: "unknown", RefundStatus: "unknown"}
	err := row.Scan(&task.ID, &task.UserID, &task.APIKeyID, &task.AccountID, &task.TaskID, &task.Model,
		&task.Protocol, &task.Endpoint, &task.Status, &task.PromptSummary, &task.RequestedResolution,
		&task.RequestedDurationSeconds, &task.CreatedAt, &task.APIKeyName)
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
		add("t.task_id=$%d", f.TaskID)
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
