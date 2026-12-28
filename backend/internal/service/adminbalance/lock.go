package adminbalance

import (
	"context"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/user"
)

// LockAdminBalance serializes the audit lookup and the balance mutation.
func LockAdminBalance(ctx context.Context, uid int64) error {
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
