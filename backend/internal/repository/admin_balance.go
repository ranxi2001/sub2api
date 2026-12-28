package repository

import (
	"context"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/user"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// LockAdminBalance serializes the audit lookup and the balance mutation.
func (r *userRepository) LockAdminBalance(ctx context.Context, uid int64) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		return errors.New("admin balance lock requires a transaction")
	}
	if _, err := tx.Client().ExecContext(ctx, `SET LOCAL lock_timeout = '1500ms'`); err != nil {
		return err
	}
	_, err := tx.Client().User.Query().Where(user.IDEQ(uid), user.DeletedAtIsNil()).ForUpdate().OnlyID(ctx)
	return err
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
