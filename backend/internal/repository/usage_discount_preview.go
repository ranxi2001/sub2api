package repository

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

//go:embed usage_discount_preview.sql
var usageDiscountPreviewSQL string

func (r *usageLogRepository) ReadDiscountPreview(ctx context.Context, start, end time.Time, in service.UsageDiscountPreviewInput) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout='25s'; SET LOCAL lock_timeout='2s'; SET LOCAL work_mem='8MB'; SET LOCAL max_parallel_workers_per_gather=0`); err != nil {
		return nil, err
	}
	overrides, err := json.Marshal(in.GroupMarginBPS)
	if err != nil {
		return nil, err
	}
	var data json.RawMessage
	err = tx.QueryRowContext(ctx, usageDiscountPreviewSQL, start, end, in.MinSpend, in.TopN, in.MarginReductionBPS, in.Algorithm, string(overrides)).Scan(&data)
	if err != nil {
		return nil, err
	}
	return data, tx.Commit()
}
