package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *affiliateRepository) IsAgent(ctx context.Context, userID int64) (bool, error) {
	var enabled bool
	err := scanSingleRow(ctx, clientFromContext(ctx, r.client), `SELECT ua.is_agent FROM user_affiliates ua JOIN users u ON u.id=ua.user_id AND u.deleted_at IS NULL AND u.status='active' WHERE ua.user_id=$1`, []any{userID}, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

func (r *affiliateRepository) SetAgentEnabled(ctx context.Context, userID int64, enabled bool) error {
	if userID <= 0 {
		return service.ErrUserNotFound
	}
	client := clientFromContext(ctx, r.client)
	if _, err := client.User.Get(ctx, userID); err != nil {
		if dbent.IsNotFound(err) {
			return service.ErrUserNotFound
		}
		return err
	}
	if _, err := ensureUserAffiliateWithClient(ctx, client, userID); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `UPDATE user_affiliates SET is_agent = $1, updated_at = NOW() WHERE user_id = $2`, enabled, userID)
	if err != nil {
		return fmt.Errorf("update agent status: %w", err)
	}
	return nil
}

func (r *affiliateRepository) SetAgentPurchaseMultiplier(ctx context.Context, agentID, groupID int64, multiplier float64) error {
	if agentID <= 0 || groupID <= 0 {
		return service.ErrAffiliateProfileNotFound
	}
	result, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_group_rates (agent_user_id, group_id, purchase_multiplier, sell_multiplier, enabled, created_at, updated_at)
		SELECT $1, g.id, $3, $3, TRUE, NOW(), NOW()
		FROM groups g
		JOIN user_affiliates ua ON ua.user_id = $1 AND ua.is_agent = TRUE
		WHERE g.id = $2 AND g.deleted_at IS NULL AND g.subscription_type='standard'
		ON CONFLICT (agent_user_id, group_id) DO UPDATE SET
			purchase_multiplier = EXCLUDED.purchase_multiplier,
			sell_multiplier = agent_group_rates.sell_multiplier,
			enabled = agent_group_rates.enabled,
			updated_at = NOW()
		WHERE agent_group_rates.sell_multiplier >= EXCLUDED.purchase_multiplier
	`, agentID, groupID, multiplier)
	if err != nil {
		return fmt.Errorf("set agent purchase multiplier: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return infraerrors.Conflict("AGENT_PURCHASE_CONFLICT", "agent/group unavailable or purchase multiplier exceeds current sale; adjust sale first")
	}
	return nil
}

func (r *affiliateRepository) ListAgentGroupRates(ctx context.Context, agentID int64) ([]service.AgentGroupRate, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT agr.group_id, g.name, agr.purchase_multiplier::double precision,
		       agr.sell_multiplier::double precision, agr.enabled
		FROM agent_group_rates agr
		JOIN groups g ON g.id = agr.group_id
		WHERE agr.agent_user_id = $1 AND g.deleted_at IS NULL
		ORDER BY g.name, g.id
	`, agentID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.AgentGroupRate, 0)
	for rows.Next() {
		var row service.AgentGroupRate
		if err := rows.Scan(&row.GroupID, &row.GroupName, &row.PurchaseMultiplier, &row.SellMultiplier, &row.Enabled); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *affiliateRepository) SetAgentSellMultiplier(ctx context.Context, agentID, groupID int64, multiplier float64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var purchase float64
	var enabled bool
	err = tx.QueryRowContext(ctx, `
		SELECT agr.purchase_multiplier::double precision, ua.is_agent AND agr.enabled
		FROM agent_group_rates agr
		JOIN user_affiliates ua ON ua.user_id = agr.agent_user_id
		JOIN groups g ON g.id=agr.group_id AND g.deleted_at IS NULL AND g.subscription_type='standard'
		JOIN users u ON u.id=ua.user_id AND u.deleted_at IS NULL AND u.status='active'
		WHERE agr.agent_user_id = $1 AND agr.group_id = $2
		FOR UPDATE OF agr, ua
	`, agentID, groupID).Scan(&purchase, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrAffiliateProfileNotFound
	}
	if err != nil {
		return err
	}
	if !enabled {
		return infraerrors.Forbidden("AGENT_REQUIRED", "agent account required")
	}
	if multiplier < purchase {
		return infraerrors.BadRequest("AGENT_PRICE_BELOW_PURCHASE", "sell multiplier must be at least purchase multiplier")
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE agent_group_rates SET sell_multiplier = $3, updated_at = NOW()
		WHERE agent_user_id = $1 AND group_id = $2
	`, agentID, groupID, multiplier); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *affiliateRepository) ListAgentSettlements(ctx context.Context, agentID int64, limit int, filters ...service.AgentLedgerFilter) ([]service.AgentUsageSettlement, error) {
	var filter service.AgentLedgerFilter
	if len(filters) > 0 {
		filter = filters[0]
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.request_id, s.user_id, COALESCE(u.email, ''), s.group_id, COALESCE(g.name, ''),
		       s.actual_cost::double precision, s.purchase_multiplier::double precision,
		       s.sell_multiplier::double precision, s.purchase_amount::double precision,
		       s.commission_amount::double precision, s.settlement_status, s.created_at, s.settled_at, s.kind, s.settlement_batch_id, s.original_id
		FROM agent_usage_settlements s
		LEFT JOIN users u ON u.id = s.user_id
		LEFT JOIN groups g ON g.id = s.group_id
		WHERE NOT s.wallet_managed AND s.agent_user_id = $1
 AND ($3::bigint=0 OR s.id<$3) AND ($4::bigint=0 OR s.user_id=$4) AND ($5::bigint=0 OR s.group_id=$5)
 AND ($6::timestamptz IS NULL OR s.created_at>=$6) AND ($7::timestamptz IS NULL OR s.created_at<$7)
		ORDER BY s.id DESC
		LIMIT $2
	`, agentID, limit, filter.BeforeID, filter.UserID, filter.GroupID, filter.StartAt, filter.EndAt)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.AgentUsageSettlement, 0)
	for rows.Next() {
		var row service.AgentUsageSettlement
		var settledAt sql.NullTime
		var originalID sql.NullInt64
		if err := rows.Scan(&row.ID, &row.RequestID, &row.UserID, &row.UserEmail, &row.GroupID, &row.GroupName,
			&row.ActualCost, &row.PurchaseMultiplier, &row.SellMultiplier, &row.PurchaseAmount,
			&row.CommissionAmount, &row.Status, &row.CreatedAt, &settledAt, &row.Kind, &row.SettlementBatchID, &originalID); err != nil {
			return nil, err
		}
		if settledAt.Valid {
			row.SettledAt = &settledAt.Time
		}
		if originalID.Valid {
			row.OriginalID = &originalID.Int64
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
