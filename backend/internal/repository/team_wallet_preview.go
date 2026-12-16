package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

func (r *teamRepository) PreviewTeamWallet(ctx context.Context, teamID, owner int64) (*service.TeamWalletPreview, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var result service.TeamWalletPreview
	var balance, frozen decimal.Decimal
	err = tx.QueryRowContext(ctx, `SELECT t.balance, t.frozen_balance, t.status='active',
		(SELECT COUNT(*) FROM api_keys k WHERE k.team_id=t.id AND k.deleted_at IS NULL)
		FROM teams t JOIN team_members m ON m.team_id=t.id AND m.user_id=t.owner_user_id
		WHERE t.id=$1 AND t.owner_user_id=$2 AND t.deleted_at IS NULL
		  AND m.role='owner' AND m.status='active' AND m.deleted_at IS NULL`, teamID, owner).Scan(&balance, &frozen, &result.Active, &result.KeyCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTeamForbidden
	}
	if err != nil {
		return nil, err
	}
	cap, err := sumOwnerWithdrawableTeamCapTx(ctx, tx, teamID, owner)
	if err != nil {
		return nil, err
	}
	if err := ensureNoUnsettledTeamBillingTx(ctx, tx, teamID); err != nil {
		if !errors.Is(err, service.ErrTeamInflightRequestsActive) {
			return nil, err
		}
		result.Pending = true
	}
	result.Balance = balance.InexactFloat64()
	result.Frozen = frozen.InexactFloat64()
	result.OwnerCap = cap.InexactFloat64()
	// The balance already excludes held funds. Never deduct frozen_balance twice.
	if !result.Pending && balance.IsPositive() {
		result.Withdrawable = decimal.Min(cap, balance).InexactFloat64()
	}
	clear := !result.Pending && frozen.IsZero()
	result.CanDissolve = clear && !balance.IsNegative() && balance.LessThanOrEqual(cap)
	result.CanTransfer = clear && result.Active && balance.IsZero()
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &result, nil
}
