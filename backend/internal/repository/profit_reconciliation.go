package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const usageAccountCostSQL = `COALESCE(account_stats_cost, usage_free_tier_quote(customer_cost_details, rate_multiplier), total_cost) * COALESCE(account_rate_multiplier, 1)`

var _ service.ReconciliationStore = (*channelRepository)(nil)

func (r *channelRepository) ReconciliationEnabled(ctx context.Context) (bool, error) {
	var enabled bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM settings WHERE key=$1 AND value='true')`, service.SettingKeyProfitReconciliationEnabled).Scan(&enabled)
	return enabled, err
}

func (r *channelRepository) SetReconciliationEnabled(ctx context.Context, on bool) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=now()`, service.SettingKeyProfitReconciliationEnabled, strconv.FormatBool(on))
	return err
}

func (r *channelRepository) ReadReconciliation(ctx context.Context, out *service.ReconciliationReport) error {
	var raw []byte
	err := r.db.QueryRowContext(ctx, `SELECT r.computed_at,COALESCE(jsonb_agg(d.result ORDER BY d.dimension,d.dimension_key) FILTER(WHERE d.result IS NOT NULL),'[]')
 FROM profit_reconciliation_runs r LEFT JOIN profit_reconciliation_days d USING(day) WHERE day=$1 GROUP BY r.day`, out.Day).Scan(&out.ComputedAt, &raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &out.Rows)
}

// The run row serializes writers across processes. Failed replacements roll
// back the marker together with the results, including on an empty day.
func (r *channelRepository) ReplaceReconciliation(ctx context.Context, start time.Time, scheduled bool, compute func(service.ReconciliationInput) []service.ReconciliationRow) error {
	day := start.Format(time.DateOnly)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	query := `INSERT INTO profit_reconciliation_runs(day) VALUES($1) ON CONFLICT(day) DO `
	if scheduled {
		query += `NOTHING`
	} else {
		query += `UPDATE SET computed_at=clock_timestamp()`
	}
	res, err := tx.ExecContext(ctx, query, day)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	end := start.AddDate(0, 0, 1)
	cfg, err := profitOperationsAccounts(ctx, tx, service.UpstreamOperationsFilter{From: start, Until: end, AccountUsage: true})
	if err != nil {
		return err
	}
	in, err := reconciliationInputs(ctx, tx, start, end, string(cfg))
	if err != nil {
		return err
	}
	raw, err := json.Marshal(compute(in))
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM profit_reconciliation_days WHERE day=$1`, day); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO profit_reconciliation_days(day,dimension,dimension_key,result)
 SELECT $1,x->>'dimension',x->>'dimension_key',x FROM jsonb_array_elements($2::jsonb) x`, day, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

// Collapse the single indexed usage window before joining account metadata.
// Only complete coverage by independent upstream reports supports a model total.
const reconciliationUsageSQL = `WITH facts AS (
 SELECT u.group_id,u.account_id,u.model,count(*) AS requests,sum(actual_cost) AS revenue,sum(total_cost) AS standard,
 sum(` + usageAccountCostSQL + `) AS cost,sum(input_tokens) AS inputs,sum(cache_read_tokens) AS reads,sum(output_tokens) AS outputs,
 CASE WHEN count(e.amount)=count(*) THEN sum(e.amount) END AS reported
 FROM usage_logs u LEFT JOIN LATERAL (
   SELECT amount FROM provider_profit_charges
   WHERE usage_log_id=u.id AND account_id=u.account_id AND local_created_at=u.created_at LIMIT 1
 ) e ON true
 WHERE u.created_at >= $1 AND u.created_at < $2 GROUP BY u.group_id,u.account_id,u.model)
 SELECT coalesce(f.group_id,0),coalesce(g.name,'#'||f.group_id::text,'未分组'),f.account_id,coalesce(c.name,'#'||f.account_id::text),
 coalesce(c.channel_id,0),coalesce(c.channel_name,''),f.model,f.requests,f.revenue,f.standard,f.cost,
 CASE WHEN c.cost_basis='current_saved_multiplier' THEN c.multiplier END,f.reported,f.inputs,f.reads,f.outputs
 FROM facts f LEFT JOIN groups g ON g.id=f.group_id
 LEFT JOIN jsonb_to_recordset($3::jsonb) c(id bigint,name text,channel_id bigint,channel_name text,multiplier numeric,cost_basis text) ON c.id=f.account_id`

const reconciliationWalletSQL = `SELECT c.id,c.name,s.currency,s.amount,count(h.amount),coalesce(avg(h.amount),0)
 FROM provider_profit_links l JOIN upstream_channels c ON c.id=l.channel_id
 JOIN provider_spend_snapshots s ON s.provider_id=l.provider_id AND s.window_from=$1 AND s.window_until=$2 AND s.amount IS NOT NULL
 LEFT JOIN generate_series(1,7) n ON true
 LEFT JOIN provider_spend_snapshots h ON h.provider_id=l.provider_id AND h.currency=s.currency
 AND h.window_from=$1::timestamptz-n*interval '24 hours' AND h.window_until=$2::timestamptz-n*interval '24 hours'
 GROUP BY c.id,c.name,s.currency,s.amount`

func reconciliationInputs(ctx context.Context, tx *sql.Tx, start, end time.Time, cfg string) (in service.ReconciliationInput, err error) {
	rows, err := tx.QueryContext(ctx, reconciliationUsageSQL, start, end, cfg)
	if err != nil {
		return in, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var u service.ReconciliationUsage
		if err = rows.Scan(&u.Group, &u.GroupName, &u.Account, &u.AccountName, &u.Channel, &u.ChannelName, &u.Model, &u.Requests, &u.Revenue, &u.Standard, &u.Cost, &u.Declared, &u.Reported, &u.Tokens[0], &u.Tokens[1], &u.Tokens[2]); err != nil {
			return in, err
		}
		in.Usage = append(in.Usage, u)
	}
	if err = rows.Err(); err != nil {
		return in, err
	}
	wallets, err := tx.QueryContext(ctx, reconciliationWalletSQL, start, end)
	if err != nil {
		return in, err
	}
	defer func() { _ = wallets.Close() }()
	for wallets.Next() {
		var w service.ReconciliationWallet
		if err = wallets.Scan(&w.Channel, &w.Name, &w.Currency, &w.Amount, &w.HistoryDays, &w.Average); err != nil {
			return in, err
		}
		in.Wallets = append(in.Wallets, w)
	}
	return in, wallets.Err()
}
