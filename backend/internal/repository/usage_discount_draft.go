package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// One global draft for the whole site; ranking and settings are not per group.
const discountDraftKey = "usage_discount_gross_margin_draft_v3"

func (r *usageLogRepository) LoadDiscountDraft(ctx context.Context) (service.DiscountDraft, error) {
	draft := service.DefaultDiscountDraft()
	var data string
	err := r.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, discountDraftKey).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return draft, nil
	}
	if err != nil {
		return draft, err
	}
	if err = json.Unmarshal([]byte(data), &draft); err == nil && (!draft.Valid() || draft.Revision < 1) {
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
	var res sql.Result
	if expected == 0 {
		res, err = r.db.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES($1,$2,now()) ON CONFLICT(key) DO NOTHING`, discountDraftKey, string(data))
	} else {
		res, err = r.db.ExecContext(ctx, `UPDATE settings SET value=$2,updated_at=now() WHERE key=$1 AND (value::jsonb->>'revision')::bigint=$3`, discountDraftKey, string(data), expected)
	}
	if err != nil {
		return draft, err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return draft, service.ErrDiscountRevision
	}
	return draft, err
}
