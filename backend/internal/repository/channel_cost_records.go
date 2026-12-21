package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.ChannelCostRepository = (*channelRepository)(nil)

const channelCostColumns = `id,channel_id,channel_name,amount::text,currency,payment_method,recharged_at,created_at`

// Resolve the same persisted wallet groups rendered by AccountOpsRuleList.
// Only the group name and provider URL are selected; no notification credentials.
const channelCostTargets = `SELECT g.value->>'id' AS id,g.value->>'name' AS name,p.base_url AS platform_url
 FROM settings s CROSS JOIN LATERAL jsonb_array_elements(
 CASE WHEN jsonb_typeof(s.value::jsonb->'groups')='array' THEN s.value::jsonb->'groups' ELSE '[]'::jsonb END) g(value)
 JOIN mature_providers p ON to_jsonb(p.id)=g.value->'provider_id'
 WHERE s.key='account_ops_notifications_v1'`

func (r *channelRepository) ListChannelRechargeTargets(ctx context.Context) ([]service.ChannelRechargeTarget, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	rows, err := r.db.QueryContext(ctx, channelCostTargets+` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.ChannelRechargeTarget{}
	for rows.Next() {
		var target service.ChannelRechargeTarget
		if err = rows.Scan(&target.ID, &target.Name, &target.PlatformURL); err != nil {
			return nil, err
		}
		target.PlatformURL, _ = service.NormalizeChannelRechargeURL(target.PlatformURL)
		out = append(out, target)
	}
	return out, rows.Err()
}

func scanChannelCost(row interface{ Scan(...any) error }) (*service.ChannelCostRecord, error) {
	var out service.ChannelCostRecord
	err := row.Scan(&out.ID, &out.ChannelID, &out.ChannelName, &out.Amount, &out.Currency, &out.PaymentMethod, &out.RechargedAt, &out.CreatedAt)
	return &out, err
}

func (r *channelRepository) ListChannelCostRecords(ctx context.Context, f service.ChannelCostFilter) (*service.ChannelCostPage, error) {
	if err := service.ValidateChannelCostFilter(f); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	out := &service.ChannelCostPage{Items: []service.ChannelCostRecord{}, Channels: []service.ChannelCostChannel{}, Page: f.Page, PageSize: f.PageSize}
	const where = ` WHERE ($1::text='' OR channel_id=$1) AND ($2::text='' OR payment_method=$2)`
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM channel_cost_records`+where, f.ChannelID, f.PaymentMethod).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+channelCostColumns+` FROM channel_cost_records`+where+` ORDER BY recharged_at DESC,id DESC LIMIT $3 OFFSET $4`, f.ChannelID, f.PaymentMethod, f.PageSize, (f.Page-1)*f.PageSize)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		item, e := scanChannelCost(rows)
		if e != nil {
			_ = rows.Close()
			return nil, e
		}
		out.Items = append(out.Items, *item)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	// Filter options include current channels and removed channels with history.
	rows, err = tx.QueryContext(ctx, `WITH targets AS (`+channelCostTargets+`)
 SELECT id,name FROM targets
 UNION ALL SELECT old.channel_id,old.channel_name FROM (
  SELECT DISTINCT ON (r.channel_id) r.channel_id,r.channel_name FROM channel_cost_records r
  WHERE NOT EXISTS(SELECT 1 FROM targets c WHERE c.id=r.channel_id)
  ORDER BY r.channel_id,r.created_at DESC,r.id DESC
 ) old ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c service.ChannelCostChannel
		if err = rows.Scan(&c.ID, &c.Name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out.Channels = append(out.Channels, c)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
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
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "channel-cost:"+d.RequestID); err != nil {
		return nil, err
	}
	out, err := scanChannelCost(tx.QueryRowContext(ctx, `SELECT `+channelCostColumns+` FROM channel_cost_records WHERE request_id=$1`, d.RequestID))
	if err == nil {
		if out.ChannelID != d.ChannelID || out.Amount != d.Amount || out.Currency != d.Currency || out.PaymentMethod != d.PaymentMethod || !out.RechargedAt.Equal(d.RechargedAt) {
			return nil, service.ErrChannelCostConflict
		}
		return out, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	var id, name, platformURL string
	err = tx.QueryRowContext(ctx, channelCostTargets+` AND g.value->>'id'=$1 FOR SHARE OF s,p`, d.ChannelID).Scan(&id, &name, &platformURL)
	if err == sql.ErrNoRows {
		return nil, service.ErrUpstreamChannelNotFound
	}
	if err != nil {
		return nil, err
	}
	out, err = scanChannelCost(tx.QueryRowContext(ctx, `INSERT INTO channel_cost_records(request_id,channel_id,channel_name,amount,currency,payment_method,recharged_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+channelCostColumns, d.RequestID, d.ChannelID, name, d.Amount, d.Currency, d.PaymentMethod, d.RechargedAt, actor))
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
