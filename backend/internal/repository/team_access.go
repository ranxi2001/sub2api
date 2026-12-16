package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var _ service.TeamAccessRepository = (*teamRepository)(nil)

type accessActor struct {
	member       int64
	role, period string
	quota        decimal.Decimal
	groups       []int64
	allowKeys    bool
}

// Writes serialize on the same team row as membership edits and key creation.
func accessMember(ctx context.Context, tx *sql.Tx, team, actor int64, lock bool) (accessActor, error) {
	var a accessActor
	query := `SELECT m.id,m.role,m.quota_limit,m.quota_period,m.allowed_group_ids,t.allow_member_key_creation
		FROM teams t JOIN team_members m ON m.team_id=t.id AND m.user_id=$2
		JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL AND u.status='active' AND u.subsite_id IS NOT DISTINCT FROM t.subsite_id
		WHERE t.id=$1 AND t.deleted_at IS NULL AND t.status='active' AND m.status='active' AND m.deleted_at IS NULL`
	if lock {
		query += " FOR UPDATE OF t,m"
	}
	err := tx.QueryRowContext(ctx, query, team, actor).Scan(&a.member, &a.role, &a.quota, &a.period, pq.Array(&a.groups), &a.allowKeys)
	if errors.Is(err, sql.ErrNoRows) {
		return a, service.ErrTeamNotMember
	}
	return a, err
}

func (r *teamRepository) CreateAccess(ctx context.Context, team, actor int64, in service.TeamAccessInput) (int64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := accessMember(ctx, tx, team, actor, true)
	if err != nil {
		return 0, err
	}
	if a.role == service.TeamRoleOwner {
		return 0, service.ErrTeamForbidden
	}
	value := decimal.NewFromFloat(in.RequestedQuota).Truncate(8)
	switch in.Kind {
	case "quota":
		if !a.quota.IsPositive() || !value.GreaterThan(a.quota) {
			return 0, service.ErrTeamInvalidAmount
		}
	case "key":
		if a.role != service.TeamRoleMember || a.allowKeys || in.GroupID == nil || !service.TeamGroupsAllowed(a.groups, []int64{*in.GroupID}) {
			return 0, service.ErrTeamForbidden
		}
		if err = validateTeamGroupList(ctx, tx, []int64{*in.GroupID}); err != nil {
			return 0, err
		}
	default:
		return 0, service.ErrTeamInvalidInput
	}
	_, err = tx.ExecContext(ctx, `UPDATE team_access_requests SET status='expired',closed_at=now()
		WHERE member_id=$1 AND kind=$2 AND expires_at<=now() AND (status='pending' OR (kind='key' AND status='approved'))`, a.member, in.Kind)
	if err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO team_access_requests(team_id,member_id,kind,reason,base_quota,quota_period,requested_quota,key_name,group_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, team, a.member, in.Kind, in.Reason, a.quota, a.period, value, in.KeyName, in.GroupID).Scan(&id)
	if err != nil {
		if teamUniqueViolation(err) {
			return 0, service.ErrTeamAccessConflict
		}
		return 0, err
	}
	if err = writeTeamActivity(ctx, tx, team, actor, "request_created", actor, id, service.TeamEventDetails{Kind: in.Kind}); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// A member can only read applications belonging to the current membership.
// Admins can additionally see ordinary members' requests, owners see all.
const accessFrom = ` FROM team_access_requests r
	JOIN team_members m ON m.id=r.member_id AND m.team_id=r.team_id
	LEFT JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL
	WHERE r.team_id=$1 AND (r.member_id=$2 OR $3='owner' OR ($3='admin' AND m.role='member'))`

func (r *teamRepository) ListAccess(ctx context.Context, team, actor int64, p pagination.PaginationParams) (*service.TeamAccessPage, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := accessMember(ctx, tx, team, actor, false)
	if err != nil {
		return nil, err
	}
	res := &service.TeamAccessPage{Items: []service.TeamAccessRequest{}, Page: max(p.Page, 1), PageSize: p.Limit()}
	err = tx.QueryRowContext(ctx, `SELECT count(*),
		count(*) FILTER(WHERE r.status='pending' AND r.expires_at>now() AND r.member_id<>$2 AND m.user_id<>$4),
		count(*) FILTER(WHERE r.status='approved' AND r.kind='key' AND r.expires_at>now() AND r.member_id=$2),
		count(*) FILTER(WHERE r.status='pending' AND r.expires_at>now() AND r.member_id=$2)`+accessFrom, team, a.member, a.role, actor).Scan(&res.Total, &res.PendingReview, &res.ReadyToClaim, &res.MyPending)
	if err != nil {
		return nil, err
	}
	res.Pages = (res.Total + int64(res.PageSize) - 1) / int64(res.PageSize)
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.team_id,m.user_id,COALESCE(u.username,''),r.kind,r.reason,r.base_quota,
		r.quota_period,r.requested_quota,r.key_name,r.group_id,
		CASE WHEN r.expires_at<=now() AND (r.status='pending' OR (r.status='approved' AND r.kind='key')) THEN 'expired' ELSE r.status END,
		r.reviewer_id,r.review_note,r.key_id,r.created_at,r.expires_at,r.reviewed_at,r.member_id=$2`+accessFrom+`
		ORDER BY (r.expires_at>now() AND ((r.status='pending' AND r.member_id<>$2)
			OR (r.kind='key' AND r.status='approved' AND r.member_id=$2))) DESC,
			(r.status='pending' AND r.expires_at>now()) DESC, r.id DESC LIMIT $4 OFFSET $5`,
		team, a.member, a.role, p.Limit(), p.Offset())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var q service.TeamAccessRequest
		var mine bool
		if err = rows.Scan(&q.ID, &q.TeamID, &q.UserID, &q.Username, &q.Kind, &q.Reason, &q.BaseQuota, &q.QuotaPeriod, &q.RequestedQuota, &q.KeyName, &q.GroupID, &q.Status, &q.ReviewerID, &q.ReviewNote, &q.KeyID, &q.CreatedAt, &q.ExpiresAt, &q.ReviewedAt, &mine); err != nil {
			return nil, err
		}
		q.CanReview = !mine && q.UserID != actor && q.Status == "pending" && (a.role == service.TeamRoleOwner || a.role == service.TeamRoleAdmin)
		q.CanClaim = mine && q.Kind == "key" && q.Status == "approved"
		q.CanCancel = mine && (q.Status == "pending" || q.CanClaim)
		res.Items = append(res.Items, q)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return res, tx.Commit()
}

func (r *teamRepository) DecideAccess(ctx context.Context, team, actor, request int64, action, note string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := accessMember(ctx, tx, team, actor, true)
	if err != nil {
		return err
	}
	var member, user int64
	var role, kind, status, period string
	var base, wanted decimal.Decimal
	var group *int64
	var groups []int64
	err = tx.QueryRowContext(ctx, `SELECT m.id,m.user_id,m.role,r.kind,r.status,r.base_quota,r.requested_quota,r.quota_period,r.group_id,m.allowed_group_ids
		FROM team_access_requests r JOIN team_members m ON m.id=r.member_id AND m.team_id=r.team_id
		WHERE r.id=$1 AND r.team_id=$2 AND r.expires_at>now() AND m.status='active' AND m.deleted_at IS NULL
		AND (r.status='pending' OR (r.kind='key' AND r.status='approved'))
		AND (m.id=$3 OR $4='owner' OR ($4='admin' AND m.role='member')) FOR UPDATE OF m,r`,
		request, team, a.member, a.role).Scan(&member, &user, &role, &kind, &status, &base, &wanted, &period, &group, pq.Array(&groups))
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrTeamAccessUnavailable
	}
	if err != nil {
		return err
	}
	if action == "cancel" {
		if member != a.member {
			return service.ErrTeamForbidden
		}
		if _, err = tx.ExecContext(ctx, `UPDATE team_access_requests SET status='cancelled',closed_at=now() WHERE id=$1`, request); err != nil {
			return err
		}
		if err = writeTeamActivity(ctx, tx, team, actor, "request_cancelled", actor, request, service.TeamEventDetails{Kind: kind}); err != nil {
			return err
		}
		return tx.Commit()
	}
	canReview := a.role == service.TeamRoleOwner || (a.role == service.TeamRoleAdmin && role == service.TeamRoleMember)
	if user == actor || !canReview {
		return service.ErrTeamForbidden
	}
	if status != "pending" {
		return service.ErrTeamAccessConflict
	}
	if action != "approve" && action != "reject" {
		return service.ErrTeamInvalidInput
	}
	if action == "approve" && kind == "key" {
		if group == nil || !service.TeamGroupsAllowed(groups, []int64{*group}) {
			return service.ErrTeamForbidden
		}
		if err = validateTeamGroupList(ctx, tx, []int64{*group}); err != nil {
			return err
		}
	}
	next := "rejected"
	if action == "approve" {
		next = "approved"
	}
	_, err = tx.ExecContext(ctx, `UPDATE team_access_requests SET status=$2,reviewer_id=$3,review_note=$4,reviewed_at=now(),
		closed_at=CASE WHEN $2='approved' AND kind='key' THEN NULL ELSE now() END,
		expires_at=CASE WHEN $2='approved' AND kind='key' THEN now()+interval '7 days' ELSE expires_at END WHERE id=$1`, request, next, actor, note)
	if err != nil {
		return err
	}
	if action == "approve" && kind == "quota" {
		result, err := tx.ExecContext(ctx, `UPDATE team_members SET quota_limit=$1,updated_at=now()
			WHERE id=$2 AND quota_limit=$3 AND quota_period=$4 AND quota_limit>0 AND quota_limit<$1`, wanted, member, base, period)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return service.ErrTeamAccessConflict
		}
	}
	details := service.TeamEventDetails{Kind: kind}
	if kind == "quota" && next == "approved" {
		old, updated := base.InexactFloat64(), wanted.InexactFloat64()
		details.Period, details.PreviousQuota, details.Quota = period, &old, &updated
	}
	if err = writeTeamActivity(ctx, tx, team, actor, "request_"+next, user, request, details); err != nil {
		return err
	}
	return tx.Commit()
}

// Fetch immutable key parameters. The grant is rechecked and consumed inside
// createTeamAPIKey, so a competing cancellation or claim cannot create a key.
func (r *teamRepository) ApprovedKey(ctx context.Context, team, actor, request int64) (string, int64, error) {
	var name string
	var group int64
	err := r.db.QueryRowContext(ctx, `SELECT r.key_name,r.group_id FROM team_access_requests r
		JOIN team_members m ON m.id=r.member_id AND m.team_id=r.team_id
		WHERE r.id=$1 AND r.team_id=$2 AND m.user_id=$3 AND m.status='active' AND m.deleted_at IS NULL
		AND r.kind='key' AND r.status='approved' AND r.expires_at>now()`, request, team, actor).Scan(&name, &group)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, service.ErrTeamAccessUnavailable
	}
	return name, group, err
}
