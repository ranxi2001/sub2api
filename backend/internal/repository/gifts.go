package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var _ service.GiftStore = (*userRepository)(nil)

// A wallet debit, not a price estimate or top-up, consumes the temporary credit.
const giftSpend = `SELECT COALESCE(SUM(q.wallet_debit),0) FROM usage_billing_quotes q
 LEFT JOIN usage_logs l ON l.api_key_id=q.api_key_id AND l.request_id=q.request_id AND l.user_id=q.debited_user_id
 WHERE q.debited_user_id=g.user_id AND q.wallet_debit>0 AND q.debited_team_id IS NULL
 AND COALESCE(l.created_at,q.created_at)>=g.issued_at AND COALESCE(l.created_at,q.created_at)<g.expires_at`

func (r *userRepository) GiftRows(ctx context.Context, uid int64) ([]service.GiftRow, error) {
	rows, err := r.sql.QueryContext(ctx, `WITH ledger AS MATERIALIZED (
 SELECT g.*,CASE WHEN expires_at IS NULL THEN 0 WHEN closed_at IS NOT NULL THEN spent ELSE (`+giftSpend+`) END AS consumed
 FROM balance_gifts g WHERE ($1::bigint=0 OR g.user_id=$1))
 SELECT id,user_id,batch_id,actor_id,label,kind,amount,issued_at,expires_at,closed_at,least(amount,consumed),
 CASE WHEN expires_at IS NULL OR closed_at IS NOT NULL OR expires_at<=now() THEN 0 ELSE greatest(0,amount-consumed) END,
 coalesce(reclaimed,0) FROM ledger ORDER BY issued_at DESC,id DESC`, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.GiftRow{}
	for rows.Next() {
		var x service.GiftRow
		if err := rows.Scan(&x.ID, &x.UserID, &x.Batch, &x.Actor, &x.Label, &x.Kind, &x.Amount, &x.Issued, &x.Expires, &x.Closed, &x.Spent, &x.Left, &x.Reclaimed); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (r *userRepository) GiftCandidates(ctx context.Context) ([]service.GiftCandidate, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT u.id,coalesce(nullif(u.username,''),left(u.email,2)||'***@'||split_part(u.email,'@',2)),
 EXISTS(SELECT 1 FROM balance_gifts g WHERE g.user_id=u.id AND g.expires_at IS NOT NULL AND g.closed_at IS NULL)
 FROM users u WHERE role='user' AND status='active' AND deleted_at IS NULL AND subsite_id IS NULL ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.GiftCandidate{}
	for rows.Next() {
		var x service.GiftCandidate
		if err := rows.Scan(&x.ID, &x.Name, &x.Busy); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (r *userRepository) giftTx(ctx context.Context) (*sql.Tx, error) {
	db, ok := r.sql.(*sql.DB)
	if !ok {
		return nil, errors.New("gift store requires sql DB")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='3s'"); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}
func (r *userRepository) IssueGifts(ctx context.Context, actor int64, in service.GiftInput) (bool, error) {
	tx, err := r.giftTx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1729))", in.Batch); err != nil {
		return false, err
	}
	var n int
	var same bool
	ids := pq.Array(in.IDs)
	err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(bool_and(actor_id=$2 AND kind=$3 AND label=$4 AND amount=$5::numeric AND hours=$6 AND user_id=ANY($7::bigint[])),false)
 FROM balance_gifts WHERE batch_id=$1`, in.Batch, actor, in.Kind, in.Label, in.Amount, in.Hours, ids).Scan(&n, &same)
	if err != nil {
		return false, err
	}
	if n > 0 {
		if n == len(in.IDs) && same {
			return true, nil
		}
		return false, service.ErrGiftConflict
	}
	// Lock in stable order, then re-check existing gifts against a fresh snapshot.
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT id FROM users WHERE id=ANY($1::bigint[]) AND role='user' AND status='active'
 AND subsite_id IS NULL AND deleted_at IS NULL ORDER BY id FOR UPDATE) x`, ids).Scan(&n)
	if err != nil {
		return false, err
	}
	if n != len(in.IDs) {
		return false, service.ErrGiftConflict
	}
	var busy bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM balance_gifts WHERE user_id=ANY($1::bigint[]) AND
 (label=$2 OR ($3::int>0 AND expires_at IS NOT NULL AND closed_at IS NULL)))`, ids, in.Label, in.Hours).Scan(&busy)
	if err != nil {
		return false, err
	}
	if busy {
		return false, service.ErrGiftConflict
	}
	res, err := tx.ExecContext(ctx, `WITH stamp AS MATERIALIZED (SELECT clock_timestamp() AS at),
 issued AS (INSERT INTO balance_gifts(batch_id,user_id,actor_id,label,kind,amount,hours,issued_at,expires_at,before_grant,after_grant)
 SELECT $1::uuid,u.id,$2,$3,$4,$5::numeric,$6::int,s.at,CASE WHEN $6::int>0 THEN s.at+$6::int*interval '1 hour' END,
 u.balance,u.balance+$5::numeric FROM users u CROSS JOIN stamp s WHERE u.id=ANY($7::bigint[])
 RETURNING user_id,amount,before_grant)
 UPDATE users u SET balance=u.balance+i.amount,updated_at=clock_timestamp() FROM issued i WHERE u.id=i.user_id AND u.balance=i.before_grant`, in.Batch, actor, in.Label, in.Kind, in.Amount, in.Hours, ids)
	if err != nil {
		return false, err
	}
	changed, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if int(changed) != len(in.IDs) {
		return false, service.ErrGiftConflict
	}
	return false, tx.Commit()
}
func (r *userRepository) giftIDs(ctx context.Context, q string) ([]int64, error) {
	rows, err := r.sql.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
func (r *userRepository) DueGifts(ctx context.Context) ([]int64, error) {
	return r.giftIDs(ctx, "SELECT id FROM balance_gifts WHERE closed_at IS NULL AND expires_at<=now() ORDER BY expires_at,id")
}
func (r *userRepository) DirtyGifts(ctx context.Context) ([]int64, error) {
	return r.giftIDs(ctx, "SELECT DISTINCT user_id FROM balance_gifts WHERE cache_dirty")
}
func (r *userRepository) CleanGifts(ctx context.Context, uid int64, cutoff time.Time) error {
	_, err := r.sql.ExecContext(ctx, "UPDATE balance_gifts SET cache_dirty=false WHERE user_id=$1 AND cache_dirty AND coalesce(closed_at,issued_at)<$2", uid, cutoff)
	return err
}
func (r *userRepository) CloseGift(ctx context.Context, id int64) error {
	tx, err := r.giftTx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var uid int64
	var amount, balance, spent decimal.Decimal
	var start, end time.Time
	err = tx.QueryRowContext(ctx, `SELECT user_id,amount,issued_at,expires_at FROM balance_gifts
 WHERE id=$1 AND closed_at IS NULL AND expires_at<=now() FOR UPDATE SKIP LOCKED`, id).Scan(&uid, &amount, &start, &end)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", uid).Scan(&balance); err != nil {
		return err
	}
	var unsafe bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM billing_balance_settlements WHERE user_id=$1 AND created_at<$3)
 OR EXISTS(SELECT 1 FROM billing_balance_pending WHERE user_id=$1 AND event_count>0)
 OR EXISTS(SELECT 1 FROM usage_billing_events WHERE completed_at IS NULL AND observed_at<$3)
 OR EXISTS(SELECT 1 FROM usage_logs l LEFT JOIN usage_billing_quotes q ON l.api_key_id=q.api_key_id AND l.request_id=q.request_id
 WHERE l.user_id=$1 AND l.created_at>=$2 AND l.created_at<$3 AND l.billing_type=0 AND l.subscription_id IS NULL AND l.actual_cost>0
 AND q.debited_team_id IS NULL AND (q.debited_user_id IS DISTINCT FROM l.user_id OR q.wallet_debit IS NULL OR q.wallet_debit<=0))`, uid, start, end).Scan(&unsafe)
	if err != nil {
		return err
	}
	if unsafe {
		return service.ErrGiftConflict
	}
	if err = tx.QueryRowContext(ctx, "SELECT ("+giftSpend+") FROM balance_gifts g WHERE id=$1", id).Scan(&spent); err != nil {
		return err
	}
	back := decimal.Max(decimal.Zero, amount.Sub(spent))
	after := balance
	if back.IsPositive() {
		if balance.LessThan(back) {
			return service.ErrGiftConflict
		}
		err = tx.QueryRowContext(ctx, "UPDATE users SET balance=balance-$1,updated_at=clock_timestamp() WHERE id=$2 AND balance>=$1 RETURNING balance", back, uid).Scan(&after)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE balance_gifts SET spent=$1,reclaimed=$2,before_close=$3,after_close=$4,
 closed_at=clock_timestamp(),cache_dirty=true WHERE id=$5 AND closed_at IS NULL`, spent, back, balance, after, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}
