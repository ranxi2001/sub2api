package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/repository/adminbalance"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *userRepository) LockAdminBalance(ctx context.Context, uid int64) error {
	return adminbalance.LockAdminBalance(ctx, uid)
}

// CreditAdminBalance updates both counters in one write to the hot row.
func (r *userRepository) CreditAdminBalance(ctx context.Context, uid int64, amount float64) (service.BalanceChange, error) {
	change, ok, err := scanBalanceChange(ctx, clientFromContext(ctx, r.client), `
		UPDATE users
		SET balance = balance + $1, total_recharged = COALESCE(total_recharged, 0) + $1, updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL AND balance + $1 >= 0
		RETURNING balance - $1, balance`, amount, uid)
	if err == nil && !ok {
		return change, service.ErrBalanceNegative
	}
	return change, err
}
