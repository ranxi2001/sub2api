package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.ChannelCostRepository = (*channelRepository)(nil)

// Reuse the current account ownership projection, without usage aggregation,
// wallet probes, creating providers, or changing any account bindings.
func channelCostOptions(ctx context.Context, tx *sql.Tx) ([]service.ChannelCostOption, error) {
	raw, err := profitOperationsAccounts(ctx, tx, service.UpstreamOperationsFilter{})
	if err != nil {
		return nil, err
	}
	return channelCostOptionsFromAccounts(raw)
}

func channelCostOptionsFromAccounts(raw []byte) ([]service.ChannelCostOption, error) {
	var accounts []struct {
		ID          int64  `json:"id"`
		Key         string `json:"key"`
		Name        string `json:"name"`
		ChannelName string `json:"channel_name"`
		Deleted     bool   `json:"deleted"`
	}
	if err := json.Unmarshal(raw, &accounts); err != nil {
		return nil, err
	}
	groups := make(map[string]service.ChannelCostOption)
	for _, a := range accounts {
		if a.Deleted {
			continue
		}
		key, name := a.Key, a.ChannelName
		if key == "" || strings.HasPrefix(key, "unknown:") {
			// Dynamic endpoints without a known owner are not one shared supplier.
			key, name = fmt.Sprintf("account:%d", a.ID), a.Name
		}
		if name == "" {
			name = key
		}
		group := groups[key]
		group.Key, group.Name = key, name
		group.Accounts++
		groups[key] = group
	}
	out := make([]service.ChannelCostOption, 0, len(groups))
	for _, group := range groups {
		out = append(out, group)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Key < out[j].Key
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (r *channelRepository) ListChannelCostOptions(ctx context.Context) ([]service.ChannelCostOption, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	out, err := channelCostOptions(ctx, tx)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

const channelCostColumns = `id,channel_key,channel_name,amount::text,currency,recharged_at,created_at`

func scanChannelCost(row interface{ Scan(...any) error }) (*service.ChannelCostRecord, error) {
	var out service.ChannelCostRecord
	err := row.Scan(&out.ID, &out.ChannelKey, &out.ChannelName, &out.Amount, &out.Currency, &out.RechargedAt, &out.CreatedAt)
	return &out, err
}

func (r *channelRepository) ListChannelCostRecords(ctx context.Context, page, size int) (*service.ChannelCostPage, error) {
	if page < 1 || page > 1000000 || size < 1 || size > 100 {
		return nil, service.ErrChannelCostValidation
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	out := &service.ChannelCostPage{Items: []service.ChannelCostRecord{}, Page: page, PageSize: size}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM channel_cost_records`).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+channelCostColumns+` FROM channel_cost_records ORDER BY recharged_at DESC,id DESC LIMIT $1 OFFSET $2`, size, (page-1)*size)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		item, err := scanChannelCost(rows)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, *item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func (r *channelRepository) CreateChannelCostRecord(ctx context.Context, d service.ChannelCostDraft, actor int64) (*service.ChannelCostRecord, error) {
	if err := service.NormalizeChannelCostDraft(&d); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize retries of this request only. A lost HTTP response can safely
	// replay the same draft, even after the source account has been removed.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "channel-cost:"+d.RequestID); err != nil {
		return nil, err
	}
	out, err := scanChannelCost(tx.QueryRowContext(ctx, `SELECT `+channelCostColumns+` FROM channel_cost_records WHERE request_id=$1`, d.RequestID))
	if err == nil {
		if out.ChannelKey != d.ChannelKey || out.Amount != d.Amount || out.Currency != d.Currency || !out.RechargedAt.Equal(d.RechargedAt) {
			return nil, service.ErrChannelCostConflict
		}
		return out, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	options, err := channelCostOptions(ctx, tx)
	if err != nil {
		return nil, err
	}
	name := ""
	for _, option := range options {
		if option.Key == d.ChannelKey {
			name = option.Name
			break
		}
	}
	if name == "" {
		return nil, service.ErrChannelCostValidation
	}
	out, err = scanChannelCost(tx.QueryRowContext(ctx, `INSERT INTO channel_cost_records(request_id,channel_key,channel_name,amount,currency,recharged_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+channelCostColumns, d.RequestID, d.ChannelKey, name, d.Amount, d.Currency, d.RechargedAt, actor))
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
