package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

var _ service.PersonalTransferReviewer = (*teamRepository)(nil)

// Manual resolution is a separate, revocable finding. The original lease is
// still available to a late charge. Any event restores normal reconciliation.
const noTransferEventSQL = `NOT EXISTS (SELECT 1 FROM usage_billing_events e
    WHERE e.payload->'command'->>'funding_lease_id'=l.id)`

const hasTransferReviewSQL = `EXISTS (SELECT 1 FROM personal_transfer_reviews r
    WHERE r.user_id=l.user_id AND r.lease_id=l.id AND r.lease_created_at=l.created_at
      AND r.revoked_at IS NULL)`

const reviewedPersonalLeaseSQL = `l.funding_state='legacy' AND l.reserved_amount IS NULL
    AND ` + hasTransferReviewSQL + ` AND ` + noTransferEventSQL

// Restrict this workflow to rows that predate reservation support. An older
// writer deployed after the migration may still own a live legacy lease.
const transferCandidateSQL = `l.user_id=$1 AND l.funding_state='legacy'
    AND l.reserved_amount IS NULL
    AND l.created_at < (SELECT applied_at FROM schema_migrations
                       WHERE filename='429_team_deposit_reservations.sql')
    AND NOT ` + hasTransferReviewSQL + ` AND ` + noTransferEventSQL

func checkTransferReviewer(ctx context.Context, tx *sql.Tx, actor int64) error {
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users
        WHERE id=$1 AND role='admin' AND status='active' AND deleted_at IS NULL AND subsite_id IS NULL)`, actor).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return service.ErrTeamForbidden
	}
	return nil
}

func loadTransferCandidates(ctx context.Context, tx *sql.Tx, actor, userID int64, lock bool) (*service.PersonalTransferReview, error) {
	f, err := readPersonalDepositFunds(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	p := &service.PersonalTransferReview{
		UserID: userID, Waiting: f.waiting, Review: f.review, Legacy: f.legacy,
		Candidates: []service.PersonalTransferCandidate{}, History: []service.PersonalTransferDecision{},
	}
	// A missing monetary receipt is not proof. Do not offer manual resolution
	// alongside an outstanding charge, hold or unsettled deferred task.
	var generation int64
	err = tx.QueryRowContext(ctx, `SELECT
        EXISTS(SELECT 1 FROM billing_balance_settlements WHERE user_id=$1)
        OR EXISTS(SELECT 1 FROM usage_billing_events e WHERE e.state='pending'
           AND (e.payload->'command'->>'UserID')::bigint=$1 AND e.payload->'command'->>'team_id' IS NULL
           AND NOT EXISTS (SELECT 1 FROM api_keys k WHERE k.id=e.api_key_id AND k.team_id IS NOT NULL))
        OR EXISTS(SELECT 1 FROM batch_image_money_holds WHERE user_id=$1 AND team_id IS NULL AND state='held')
        OR EXISTS(SELECT 1 FROM video_precharges v WHERE v.user_id=$1 AND v.state NOT IN ('settled','refunded')
           AND NOT EXISTS (SELECT 1 FROM api_keys k WHERE k.id=v.api_key_id AND k.team_id IS NOT NULL)),
        (SELECT coalesce(max(id),0) FROM personal_transfer_reviews WHERE user_id=$1)`, userID).Scan(&p.FundsPending, &generation)
	if err != nil {
		return nil, err
	}
	p.FundsPending = p.FundsPending || f.frozenMismatch || !f.pending.IsZero() || !f.frozen.IsZero()
	query := `SELECT l.id,l.created_at FROM personal_transfer_leases l WHERE ` + transferCandidateSQL + `
        ORDER BY l.created_at,l.id LIMIT $2`
	if lock {
		query += " FOR UPDATE OF l"
	}
	rows, err := tx.QueryContext(ctx, query, userID, service.PersonalTransferReviewLimit+1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	digest := sha256.New()
	// Bind both principals and the complete displayed set. The generation
	// invalidates an old form even after approval followed by revocation.
	fmt.Fprintf(digest, "personal-review-v1/%d/%d/%d/", actor, userID, generation)
	for rows.Next() {
		var item service.PersonalTransferCandidate
		if err := rows.Scan(&item.ID, &item.CreatedAt); err != nil {
			return nil, err
		}
		fmt.Fprintf(digest, "%q/%d/", item.ID, item.CreatedAt.UnixMicro())
		if len(p.Candidates) == service.PersonalTransferReviewLimit {
			p.HasMore = true
			break
		}
		p.Candidates = append(p.Candidates, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(p.Candidates) > 0 && !p.FundsPending {
		p.Snapshot = hex.EncodeToString(digest.Sum(nil))
	}
	return p, nil
}

func loadPersonalTransferTraces(ctx context.Context, tx *sql.Tx, p *service.PersonalTransferReview) error {
	if p.Review == p.Legacy {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,created_at,origin_api_key_id,origin_client_request_id,origin_turn
		FROM personal_transfer_leases WHERE user_id=$1 AND reserved_amount IS NULL
		AND (funding_state='review' OR (funding_state='active' AND created_at<=now()-interval '15 minutes'))
		ORDER BY created_at,id LIMIT $2`, p.UserID, service.PersonalTransferReviewLimit)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var trace service.PersonalTransferTrace
		if err := rows.Scan(&trace.ID, &trace.CreatedAt, &trace.APIKeyID, &trace.ClientRequestID, &trace.Turn); err != nil {
			return err
		}
		p.Traces = append(p.Traces, trace)
	}
	return rows.Err()
}

func (r *teamRepository) PersonalTransferReview(ctx context.Context, actor, userID int64) (*service.PersonalTransferReview, error) {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = checkTransferReviewer(ctx, tx, actor); err != nil {
		return nil, err
	}
	result, err := loadTransferCandidates(ctx, tx, actor, userID, false)
	if err != nil {
		return nil, err
	}
	if err := loadPersonalTransferTraces(ctx, tx, result); err != nil {
		return nil, err
	}
	// Keep every outstanding decision reachable for revocation. Cap only
	// historical reversals; the full audit record stays in PostgreSQL.
	rows, err := tx.QueryContext(ctx, `WITH history AS (
        SELECT batch_id,count(*) AS n,reviewed_at,reviewed_by,reason,revoked_at,revoked_by,revoke_reason,
               row_number() OVER (PARTITION BY (revoked_at IS NULL) ORDER BY revoked_at DESC,batch_id) AS pos
          FROM personal_transfer_reviews WHERE user_id=$1
          GROUP BY batch_id,reviewed_at,reviewed_by,reason,revoked_at,revoked_by,revoke_reason)
        SELECT batch_id,n,reviewed_at,reviewed_by,reason,revoked_at,revoked_by,revoke_reason FROM history
         WHERE revoked_at IS NULL OR pos<=20
         ORDER BY (revoked_at IS NULL) DESC,reviewed_at DESC,batch_id`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var d service.PersonalTransferDecision
		if err := rows.Scan(&d.BatchID, &d.Count, &d.ReviewedAt, &d.ReviewedBy, &d.Reason, &d.RevokedAt, &d.RevokedBy, &d.RevokeReason); err != nil {
			return nil, err
		}
		result.History = append(result.History, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *teamRepository) ChangePersonalTransferReview(ctx context.Context, actor, userID int64, c service.PersonalTransferReviewChange) (*service.PersonalTransferDecision, error) {
	if !c.Valid() {
		return nil, service.ErrTeamInvalidInput
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize with deposits and changes to admin authority. Always acquire
	// both rows in ID order, including when the actor is the contributor.
	var authorized, found bool
	err = tx.QueryRowContext(ctx, `WITH locked AS MATERIALIZED (
        SELECT id,role,status,subsite_id FROM users
         WHERE id IN ($1,$2) AND deleted_at IS NULL ORDER BY id FOR NO KEY UPDATE)
        SELECT EXISTS(SELECT 1 FROM locked WHERE id=$1 AND role='admin'
                     AND status='active' AND subsite_id IS NULL),
               EXISTS(SELECT 1 FROM locked WHERE id=$2)`, actor, userID).Scan(&authorized, &found)
	if err != nil {
		return nil, err
	}
	if !authorized {
		return nil, service.ErrTeamForbidden
	}
	if !found {
		return nil, service.ErrUserNotFound
	}
	batch := c.BatchID
	if c.Action == "revoke" {
		result, err := tx.ExecContext(ctx, `UPDATE personal_transfer_reviews
            SET revoked_at=now(),revoked_by=$3,revoke_reason=$4
            WHERE user_id=$1 AND batch_id=$2 AND revoked_at IS NULL`, userID, batch, actor, c.Reason)
		if err != nil {
			return nil, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, service.ErrPersonalTransferReviewChanged
		}
	} else {
		p, err := loadTransferCandidates(ctx, tx, actor, userID, true)
		if err != nil {
			return nil, err
		}
		if p.FundsPending || c.Snapshot != p.Snapshot {
			return nil, service.ErrPersonalTransferReviewChanged
		}
		allowed := make(map[string]bool, len(p.Candidates))
		for _, item := range p.Candidates {
			allowed[item.ID] = true
		}
		for _, id := range c.IDs {
			if !allowed[id] {
				return nil, service.ErrPersonalTransferReviewChanged
			}
		}
		batch = uuid.NewString()
		result, err := tx.ExecContext(ctx, `INSERT INTO personal_transfer_reviews
            (user_id,batch_id,lease_id,lease_created_at,reviewed_by,reason)
            SELECT l.user_id,$2,l.id,l.created_at,$3,$4
            FROM personal_transfer_leases l WHERE `+transferCandidateSQL+`
            AND l.id=ANY($5::text[])`, userID, batch, actor, c.Reason, pq.Array(c.IDs))
		if err != nil {
			return nil, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n != int64(len(c.IDs)) {
			return nil, service.ErrPersonalTransferReviewChanged
		}
	}
	var result service.PersonalTransferDecision
	err = tx.QueryRowContext(ctx, `SELECT batch_id,count(*),reviewed_at,reviewed_by,reason,revoked_at,revoked_by,revoke_reason
        FROM personal_transfer_reviews WHERE user_id=$1 AND batch_id=$2
        GROUP BY batch_id,reviewed_at,reviewed_by,reason,revoked_at,revoked_by,revoke_reason`, userID, batch).
		Scan(&result.BatchID, &result.Count, &result.ReviewedAt, &result.ReviewedBy, &result.Reason, &result.RevokedAt, &result.RevokedBy, &result.RevokeReason)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &result, nil
}
