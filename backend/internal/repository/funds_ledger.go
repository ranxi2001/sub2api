package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.FundsLedgerRepository = (*channelRepository)(nil)

// The owner defines all site book values as CNY. Use the order's book amount,
// never the crypto transfer quantity or a market FX rate. The recharge view
// uses the same CNY amounts; stored provider snapshots remain unchanged.
const fundsLedgerQuery = userRechargeRecordsCTE + `,
income_rows AS (
 SELECT id,user_id,user_account,user_name,source,kind,ledger_amount AS amount,'CNY'::text AS currency,
  CASE WHEN source='payment' THEN 'order_amount' ELSE amount_basis END AS amount_basis,
  credited_amount,method,method_detail,status,refund_amount,'CNY'::text AS refund_currency,recharged_at,
  ledger_amount IS NOT NULL AND ledger_amount ~ '^[0-9]+(\.[0-9]+)?$' AS included
 FROM all_records
), cost_rows AS (
 SELECT id,channel_id,channel_name,amount::text,'CNY'::text AS currency,payment_method,recharged_at,created_at
 FROM channel_cost_records WHERE recharged_at >= $1 AND recharged_at < $2
), cost_details AS (
 SELECT * FROM cost_rows WHERE $6::text='' OR channel_id=$6
), totals AS (
 SELECT COALESCE((SELECT sum(amount::numeric) FROM income_rows WHERE included),0) AS income,
  COALESCE((SELECT sum(amount::numeric) FROM cost_rows),0) AS cost
), breakdown AS (
 SELECT channel_id,(array_agg(channel_name ORDER BY recharged_at DESC,id DESC))[1] AS channel_name,
  NULL::text AS income,round(sum(amount::numeric),8)::text AS cost,
  round(-sum(amount::numeric),8)::text AS profit,count(*) AS records
 FROM cost_rows WHERE $7::boolean GROUP BY channel_id
 UNION ALL
 SELECT '','',round(income,8)::text,'0',round(income,8)::text,(SELECT count(*) FROM income_rows)
 FROM totals WHERE $7 AND EXISTS(SELECT 1 FROM income_rows)
)
SELECT json_build_object(
 'rows',CASE WHEN $7 THEN COALESCE((SELECT json_agg(b ORDER BY channel_id='',cost::numeric DESC,channel_id) FROM breakdown b),'[]'::json) END,
 'summary',(SELECT json_build_object('income',round(income,8)::text,'cost',round(cost,8)::text,
  'profit',round(income-cost,8)::text,'margin',round(100*(income-cost)/NULLIF(income,0),8)::text,
  'complete',NOT EXISTS(SELECT 1 FROM income_rows WHERE NOT included),
  'unknown_income',(SELECT count(*) FROM income_rows WHERE NOT included),
  'book_value_income',(SELECT count(*) FROM income_rows WHERE included AND amount_basis='credited'),
  'refunded_orders',(SELECT count(*) FROM income_rows WHERE refund_amount IS NOT NULL)) FROM totals),
 'income',json_build_object('total',(SELECT count(*) FROM income_rows),'items',COALESCE((SELECT json_agg(v ORDER BY recharged_at DESC,id DESC) FROM (
  SELECT * FROM income_rows ORDER BY recharged_at DESC,id DESC LIMIT $3 OFFSET $4) v),'[]'::json)),
 'costs',json_build_object('total',(SELECT count(*) FROM cost_details),'items',COALESCE((SELECT json_agg(v ORDER BY recharged_at DESC,id DESC) FROM (
  SELECT * FROM cost_details ORDER BY recharged_at DESC,id DESC LIMIT $3 OFFSET $5) v),'[]'::json)),
 'unlinked_legacy_card_orders',(SELECT count(*) FROM catfk_orders WHERE status='redeemed' AND cardinality(receipt_redeem_ids)=0 AND redeemed_at >= $1 AND redeemed_at < $2)
)`

func (r *channelRepository) ReadFundsLedger(ctx context.Context, f service.FundsLedgerFilter) (*service.FundsLedgerSnapshot, error) {
	if err := service.NormalizeFundsLedgerFilter(&f); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout='9s'; SET LOCAL work_mem='8MB'; SET LOCAL max_parallel_workers_per_gather=0`); err != nil {
		return nil, err
	}
	var raw []byte
	if err = tx.QueryRowContext(ctx, fundsLedgerQuery, f.From, f.Until, f.PageSize, (f.IncomePage-1)*f.PageSize, (f.CostPage-1)*f.PageSize, f.CostChannelID, f.Breakdown).Scan(&raw); err != nil {
		return nil, err
	}
	out := &service.FundsLedgerSnapshot{From: f.From, Until: f.Until, QueriedAt: time.Now().UTC(), Currency: "CNY"}
	if err = json.Unmarshal(raw, out); err != nil {
		return nil, err
	}
	out.Income.Page, out.Income.PageSize = f.IncomePage, f.PageSize
	out.Costs.Page, out.Costs.PageSize = f.CostPage, f.PageSize
	return out, tx.Commit()
}
