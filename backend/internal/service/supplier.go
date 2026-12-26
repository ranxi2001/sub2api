package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/ent"
)

const SettingKeySupplierInviteToken = "supplier_invite_token"
const SettingKeyPaofuOpsEnabled = "paofu_ops_enabled"

func (s *SettingService) SupplierInviteToken(ctx context.Context, regenerate bool) (string, error) {
	if !regenerate {
		return s.settingRepo.GetValue(ctx, SettingKeySupplierInviteToken)
	}
	token := rand.Text()
	return token, s.settingRepo.Set(ctx, SettingKeySupplierInviteToken, token)
}

func (s *SettingService) matchesSupplierInvite(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	current, err := s.SupplierInviteToken(ctx, false)
	if errors.Is(err, ErrSettingNotFound) {
		return false, nil
	}
	return subtle.ConstantTimeCompare([]byte(current), []byte(token)) == 1, err
}

func (s *adminServiceImpl) updateUserWithSupplier(ctx context.Context, user *User, fields UserUpdateFields, enabled *bool) error {
	if enabled == nil {
		return s.userRepo.Update(ctx, user, fields)
	}
	tx := ent.TxFromContext(ctx)
	owned := tx == nil
	if owned {
		var err error
		tx, err = s.entClient.Tx(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		ctx = ent.NewTxContext(ctx, tx)
	}
	if err := s.userRepo.Update(ctx, user, fields); err != nil {
		return err
	}
	if err := setSupplierIdentity(ctx, tx.Client(), user, *enabled, "grant"); err != nil {
		return err
	}
	if owned {
		return tx.Commit()
	}
	return nil
}

func setSupplierIdentity(ctx context.Context, client *ent.Client, user *User, enabled bool, source string) error {
	rows, err := client.QueryContext(ctx, `SELECT supplier_id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, user.ID)
	if err != nil {
		return err
	}
	if err = scanSupplierRow(rows, &user.SupplierID); err != nil {
		return err
	}
	if !enabled {
		if user.SupplierID == nil {
			return nil
		}
		if _, err = client.ExecContext(ctx, `UPDATE suppliers SET status='disabled',updated_at=NOW() WHERE id=$1`, *user.SupplierID); err != nil {
			return err
		}
		_, err = client.ExecContext(ctx, `WITH stopped AS (
 UPDATE accounts SET supplier_paused=true,schedulable=false,updated_at=NOW() WHERE supplier_id=$1 RETURNING id)
 INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM stopped`, *user.SupplierID)
		return err
	}
	if user.SupplierID != nil {
		result, err := client.ExecContext(ctx, `UPDATE suppliers SET status='active',updated_at=NOW() WHERE id=$1 AND deleted_at IS NULL`, *user.SupplierID)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count > 0 {
			return err
		}
	}
	rows, err = client.QueryContext(ctx, `WITH profile AS (
 INSERT INTO suppliers(name,source) SELECT COALESCE(NULLIF(trim(username),''),split_part(email,'@',1)),$2 FROM users WHERE id=$1 RETURNING id)
 UPDATE users SET supplier_id=profile.id,updated_at=NOW() FROM profile WHERE users.id=$1 RETURNING supplier_id`, user.ID, source)
	if err != nil {
		return err
	}
	return scanSupplierRow(rows, &user.SupplierID)
}

func scanSupplierRow(rows *sql.Rows, dest ...any) error {
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	if err := rows.Scan(dest...); err != nil {
		return err
	}
	return rows.Close()
}

func LockSupplierDefaultRate(ctx context.Context, client *ent.Client, supplierID int64) (*float64, error) {
	rows, err := client.QueryContext(ctx, `SELECT default_settlement_rate FROM suppliers WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR SHARE`, supplierID)
	if err != nil {
		return nil, err
	}
	var rate *float64
	err = scanSupplierRow(rows, &rate)
	return rate, err
}

type supplierActorKey struct{}

func WithSupplierActor(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, supplierActorKey{}, id)
}

func SupplierActor(ctx context.Context) int64 {
	id, _ := ctx.Value(supplierActorKey{}).(int64)
	return id
}
