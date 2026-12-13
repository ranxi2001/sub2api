package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func discountDraftKey(id int64) string {
	return fmt.Sprintf("usage_discount_gross_margin_draft_v2:%d", id)
}
func (r *usageLogRepository) LoadDiscountDraft(ctx context.Context, id int64) (service.DiscountDraft, error) {
	draft := service.DefaultDiscountDraft(id)
	var data sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT s.value FROM groups g LEFT JOIN settings s ON s.key=$2 WHERE g.id=$1 AND g.deleted_at IS NULL AND g.status='active' AND g.subscription_type='standard'`, id, discountDraftKey(id)).Scan(&data)
	if err != nil || !data.Valid {
		return draft, err
	}
	if err = json.Unmarshal([]byte(data.String), &draft); err == nil && (!draft.Valid() || draft.Revision < 1 || draft.GroupID != id) {
		err = errors.New("invalid saved discount draft")
	}
	return draft, err
}
func (r *usageLogRepository) SaveDiscountDraft(ctx context.Context, draft service.DiscountDraft) (service.DiscountDraft, error) {
	expected := draft.Revision
	if !draft.Valid() || expected < 0 || expected >= 1<<53-1 {
		return draft, errors.New("invalid discount draft")
	}
	draft.Revision++
	data, err := json.Marshal(draft)
	if err != nil {
		return draft, err
	}
	// Create only at revision zero; an update must CAS an existing, matching revision.
	res, err := r.db.ExecContext(ctx, `INSERT INTO settings(key,value) SELECT $2,$3 FROM groups g WHERE g.id=$1 AND g.deleted_at IS NULL AND g.status='active' AND g.subscription_type='standard' AND ($4::bigint=0 OR EXISTS(SELECT 1 FROM settings WHERE key=$2))
 ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=now() WHERE (settings.value::jsonb->>'revision')::bigint=$4`, draft.GroupID, discountDraftKey(draft.GroupID), string(data), expected)
	if err != nil {
		return draft, err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return draft, service.ErrDiscountRevision
	}
	return draft, err
}
