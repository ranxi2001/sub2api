package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

var _ service.TeamUsageReader = (*teamRepository)(nil)

const teamUsageModel = "COALESCE(NULLIF(l.requested_model, ''), l.model)"
const teamUsageCost = "COALESCE(q.wallet_debit, l.actual_cost, 0)"
const teamUsageCache = "COALESCE(l.cache_creation_tokens,0) + COALESCE(l.cache_read_tokens,0)"

// The key's funding scope is immutable. Keep soft-deleted keys and former
// members in the report. Do not include payloads, credentials or upstream data.
func teamUsageSource(teamID int64, f service.TeamUsageFilter) (string, []any) {
	query := ` FROM usage_logs l
		JOIN api_keys k ON k.id = l.api_key_id AND k.user_id = l.user_id
		LEFT JOIN usage_billing_quotes q ON q.request_id = l.request_id AND q.api_key_id = k.id AND q.debited_team_id = k.team_id
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN team_members m ON m.team_id = k.team_id AND m.user_id = l.user_id AND m.deleted_at IS NULL
		WHERE k.team_id = $1 AND l.created_at >= $2 AND l.created_at < $3`
	args := []any{teamID, f.Start, f.End.AddDate(0, 0, 1)}
	if f.UserID > 0 {
		args = append(args, f.UserID)
		query += fmt.Sprintf(" AND l.user_id = $%d", len(args))
	}
	if f.KeyID > 0 {
		args = append(args, f.KeyID)
		query += fmt.Sprintf(" AND k.id = $%d", len(args))
	}
	if f.GroupID > 0 {
		args = append(args, f.GroupID)
		query += fmt.Sprintf(" AND l.group_id = $%d", len(args))
	}
	if f.Model != "" {
		args = append(args, f.Model)
		query += fmt.Sprintf(" AND strpos(lower("+teamUsageModel+"), lower($%d)) > 0", len(args))
	}
	return query, args
}

func (r *teamRepository) ReadTeamUsage(ctx context.Context, teamID, actor int64, f service.TeamUsageFilter, p pagination.PaginationParams) (*service.TeamUsagePage, error) {
	page, size := normalizeTeamPagination(p)
	out := &service.TeamUsagePage{
		Page: page, PageSize: size, Items: []service.TeamUsageLog{},
		Summary: service.TeamUsageSummary{TeamID: teamID, StartDate: f.Start.Format("2006-01-02"),
			EndDate: f.End.Format("2006-01-02"), Members: []service.TeamMemberUsageItem{}},
	}
	// One snapshot keeps totals and the page in sync while calls are settling.
	tx, err := r.teamReportSnapshot(ctx, teamID, actor, f.UserID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	source, args := teamUsageSource(teamID, f)
	rows, err := tx.QueryContext(ctx, `SELECT l.user_id, COALESCE(u.username,''), COALESCE(m.role,'removed'),
		COALESCE(m.status,'removed'), COUNT(*), SUM(l.input_tokens), SUM(l.output_tokens),
		SUM(`+teamUsageCache+`), SUM(l.total_cost), SUM(`+teamUsageCost+`) AS spent`+
		source+` GROUP BY l.user_id,u.username,m.role,m.status ORDER BY spent DESC,l.user_id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var total, actual decimal.Decimal
	for rows.Next() {
		var m service.TeamMemberUsageItem
		var listed, spent decimal.Decimal
		if err = rows.Scan(&m.UserID, &m.Username, &m.Role, &m.Status, &m.Requests, &m.InputTokens,
			&m.OutputTokens, &m.CacheTokens, &listed, &spent); err != nil {
			return nil, err
		}
		m.TotalCost, _ = listed.Float64()
		m.ActualCost, _ = spent.Float64()
		out.Summary.Members = append(out.Summary.Members, m)
		out.Summary.Requests += m.Requests
		out.Summary.InputTokens += m.InputTokens
		out.Summary.OutputTokens += m.OutputTokens
		out.Summary.CacheTokens += m.CacheTokens
		total = total.Add(listed)
		actual = actual.Add(spent)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	out.Summary.TotalCost, _ = total.Float64()
	out.Summary.ActualCost, _ = actual.Float64()
	out.Total = out.Summary.Requests
	out.Pages = (out.Total + int64(size) - 1) / int64(size)

	if int64(p.Offset()) < out.Total {
		err = walkTeamUsage(ctx, tx, teamID, source, args, size, p.Offset(), func(item service.TeamUsageLog) error {
			out.Items = append(out.Items, item)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

func (r *teamRepository) WalkTeamUsage(ctx context.Context, teamID, actor int64, f service.TeamUsageFilter, visit func(service.TeamUsageLog) error) error {
	tx, err := r.teamReportSnapshot(ctx, teamID, actor, f.UserID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	source, args := teamUsageSource(teamID, f)
	if err := walkTeamUsage(ctx, tx, teamID, source, args, 0, 0, visit); err != nil {
		return err
	}
	return tx.Commit()
}

func walkTeamUsage(ctx context.Context, db *sql.Tx, teamID int64, source string, args []any, limit, offset int, visit func(service.TeamUsageLog) error) error {
	query := `SELECT l.id,l.user_id,COALESCE(u.username,''),k.id,k.name,COALESCE(l.group_id,0),` + teamUsageModel + `,
 l.input_tokens,l.output_tokens,` + teamUsageCache + `,l.total_cost,` + teamUsageCost + `,l.created_at` +
		source + ` ORDER BY l.created_at DESC,l.id DESC`
	if limit > 0 {
		query += fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
		args = append(args, limit, offset)
	}
	logs, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = logs.Close() }()
	for logs.Next() {
		item := service.TeamUsageLog{TeamID: teamID}
		if err = logs.Scan(&item.ID, &item.UserID, &item.Username, &item.APIKeyID, &item.KeyName, &item.GroupID,
			&item.Model, &item.InputTokens, &item.OutputTokens, &item.CacheTokens,
			&item.TotalCost, &item.ActualCost, &item.CreatedAt); err != nil {
			return err
		}
		if err = visit(item); err != nil {
			return err
		}
	}
	return logs.Err()
}

var _ service.TeamWalletExportReader = (*teamRepository)(nil)

// The export uses one read-only snapshot, including the membership check.
// Never fetch email addresses or personal balances for a team download.
func (r *teamRepository) WalkTeamLedger(ctx context.Context, team, actor int64, visit func(service.TeamWalletLedgerEntry) error) error {
	tx, err := r.managerSnapshot(ctx, team, actor)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT l.id,l.team_id,l.actor_user_id,COALESCE(u.username,''),l.action,l.amount,l.team_balance_after,l.ref_id,l.note,l.created_at
 FROM team_wallet_ledger l LEFT JOIN users u ON u.id=l.actor_user_id AND u.deleted_at IS NULL
 WHERE l.team_id=$1 ORDER BY l.created_at DESC,l.id DESC`, team)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var entry service.TeamWalletLedgerEntry
		if err = rows.Scan(&entry.ID, &entry.TeamID, &entry.ActorUserID, &entry.ActorUsername, &entry.Action, &entry.Amount, &entry.TeamBalanceAfter, &entry.RefID, &entry.Note, &entry.CreatedAt); err != nil {
			return err
		}
		if err = visit(entry); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return tx.Commit()
}
