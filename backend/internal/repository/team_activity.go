package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type teamActivityExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func writeTeamActivity(ctx context.Context, tx teamActivityExecutor, team, actor int64, action string, target, object int64, details service.TeamEventDetails) error {
	data, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO team_activity(team_id,actor_user_id,action,target_user_id,object_id,details)
		VALUES($1,$2,$3,NULLIF($4::bigint,0),NULLIF($5::bigint,0),$6::jsonb)`, team, actor, action, target, object, string(data))
	return err
}

func (r *teamRepository) managerSnapshot(ctx context.Context, team, user int64) (*sql.Tx, error) {
	return r.teamReportSnapshot(ctx, team, user, 0)
}

// Only a strictly personal usage query may run without a management role.
// Check it in the same snapshot as the report so role changes between the
// service check and the first query cannot expose another member's data.
func (r *teamRepository) teamReportSnapshot(ctx context.Context, team, user, usageUser int64) (*sql.Tx, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_members m
		JOIN teams t ON m.team_id=t.id AND t.deleted_at IS NULL
		JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL AND u.status='active'
		AND u.subsite_id IS NOT DISTINCT FROM t.subsite_id
		WHERE m.team_id=$1 AND m.user_id=$2 AND m.status='active' AND m.deleted_at IS NULL
		  AND (m.role IN ('owner','admin') OR ($3::bigint>0 AND m.user_id=$3)))`, team, user, usageUser).Scan(&allowed)
	if err != nil || !allowed {
		_ = tx.Rollback()
		if err != nil {
			return nil, err
		}
		return nil, service.ErrTeamForbidden
	}
	return tx, nil
}

func (r *teamRepository) ReadTeamAttention(ctx context.Context, team, user int64) (*service.TeamAttention, error) {
	tx, err := r.managerSnapshot(ctx, team, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res := &service.TeamAttention{NearLimit: []service.TeamAttentionMember{}}
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_invitations WHERE team_id=$1
		AND status='pending' AND expires_at>now() AND used_count<max_uses`, team).Scan(&res.PendingInvitations); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.user_id,COALESCE(u.username,''),team_quota_used(m.quota_period,m.quota_month_start,m.quota_used),m.quota_limit
		FROM team_members m LEFT JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL
		WHERE m.team_id=$1 AND m.status='active' AND m.deleted_at IS NULL AND m.quota_limit>0
		  AND team_quota_used(m.quota_period,m.quota_month_start,m.quota_used)>=m.quota_limit*0.8
		ORDER BY team_quota_used(m.quota_period,m.quota_month_start,m.quota_used)/NULLIF(m.quota_limit,0) DESC,m.id LIMIT 5`, team)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var item service.TeamAttentionMember
		if err = rows.Scan(&item.UserID, &item.Username, &item.Used, &item.Limit); err != nil {
			return nil, err
		}
		res.NearLimit = append(res.NearLimit, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return res, tx.Commit()
}

func (r *teamRepository) ReadTeamActivity(ctx context.Context, team, user int64, p pagination.PaginationParams) ([]service.TeamActivity, int64, error) {
	tx, err := r.managerSnapshot(ctx, team, user)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var total int64
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM team_activity WHERE team_id=$1", team).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id,e.actor_user_id,COALESCE(a.username,''),e.action,e.target_user_id,COALESCE(t.username,''),e.object_id,e.details,e.created_at
		FROM team_activity e LEFT JOIN users a ON a.id=e.actor_user_id AND a.deleted_at IS NULL
		LEFT JOIN users t ON t.id=e.target_user_id AND t.deleted_at IS NULL
		WHERE e.team_id=$1 ORDER BY e.id DESC LIMIT $2 OFFSET $3`, team, p.Limit(), p.Offset())
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	events := make([]service.TeamActivity, 0)
	for rows.Next() {
		var item service.TeamActivity
		var details []byte
		if err = rows.Scan(&item.ID, &item.ActorID, &item.ActorName, &item.Action, &item.TargetID, &item.TargetName, &item.ObjectID, &details, &item.CreatedAt); err != nil {
			return nil, 0, err
		}
		if err = json.Unmarshal(details, &item.Details); err != nil {
			return nil, 0, err
		}
		events = append(events, item)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	return events, total, tx.Commit()
}

func teamSettingChanges(a, b *service.Team) []string {
	sameLimit := func(x, y *float64) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
	var out []string
	if a.Name != b.Name || a.Description != b.Description {
		out = append(out, "profile")
	}
	if a.Status != b.Status {
		out = append(out, "status")
	}
	if a.MaxMembers != b.MaxMembers || a.MaxAPIKeys != b.MaxAPIKeys {
		out = append(out, "capacity")
	}
	if a.AllowMemberKeyCreation != b.AllowMemberKeyCreation {
		out = append(out, "self_service")
	}
	if !sameLimit(a.DailyLimitUSD, b.DailyLimitUSD) || !sameLimit(a.MonthlyLimitUSD, b.MonthlyLimitUSD) {
		out = append(out, "budget")
	}
	return out
}
