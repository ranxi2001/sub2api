package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.UserRechargeRepository = (*channelRepository)(nil)

// Financial history is read from durable facts, not the current user balance.
// Never return codes, trade numbers, provider credentials, or raw snapshots.
const userRechargeRecordsCTE = `WITH paid AS (
 SELECT p.id,p.user_id,p.user_email,p.user_name,p.order_type,p.pay_amount,p.amount,p.refund_amount,p.status,p.payment_type,p.paid_at,
  p.provider_snapshot->>'crypto_amount' AS crypto_amount,
  lower(COALESCE(NULLIF(p.provider_snapshot->>'provider_key',''),NULLIF(p.provider_key,''),p.payment_type)) AS method_key,
  CASE WHEN upper(p.provider_snapshot->>'currency') ~ '^[A-Z]{3,4}$' THEN upper(p.provider_snapshot->>'currency') END AS order_currency
 FROM payment_orders p
 WHERE p.paid_at >= $1 AND p.paid_at < $2 AND p.order_type IN ('balance','subscription')
), payments AS (
 SELECT 'payment:'||p.id AS id,p.user_id,COALESCE(u.email,p.user_email,'') AS user_account,
  COALESCE(u.username,p.user_name,'') AS user_name,'payment'::text AS source,p.order_type AS kind,
  CASE WHEN p.method_key IN ('binance_pay','okx_pay') AND p.crypto_amount ~ '^[0-9]{1,16}(\.[0-9]{1,8})?$'
   THEN p.crypto_amount ELSE p.pay_amount::text END AS amount,
  CASE WHEN p.method_key IN ('binance_pay','okx_pay') AND p.crypto_amount ~ '^[0-9]{1,16}(\.[0-9]{1,8})?$'
   THEN 'USDT' ELSE p.order_currency END AS currency,
  CASE WHEN p.method_key IN ('binance_pay','okx_pay') AND p.crypto_amount ~ '^[0-9]{1,16}(\.[0-9]{1,8})?$'
   THEN 'paid' ELSE 'order_amount' END AS amount_basis,
  CASE WHEN p.order_type='balance' THEN p.amount::text END AS credited_amount,
  CASE WHEN p.method_key IN ('binance_pay','okx_pay','bepusdt','easypay','stripe','airwallex') THEN p.method_key
   WHEN p.method_key IN ('alipay','alipay_direct') THEN 'alipay'
   WHEN p.method_key IN ('wxpay','wxpay_direct') THEN 'wxpay'
   WHEN p.method_key IN ('card','link') THEN 'stripe'
   WHEN p.method_key LIKE 'usdt.%' OR p.method_key LIKE 'usdc.%' THEN 'bepusdt'
   ELSE 'unknown' END AS method,
  CASE WHEN p.payment_type IN ('alipay','wxpay') OR p.payment_type ~ '^(usdt|usdc)\.[a-z0-9]{2,16}$' THEN p.payment_type ELSE '' END AS method_detail,
  p.status,CASE WHEN p.refund_amount>0 THEN p.refund_amount::text END AS refund_amount,p.order_currency AS refund_currency,p.paid_at AS recharged_at,p.pay_amount::text AS ledger_amount
 FROM paid p LEFT JOIN users u ON u.id=p.user_id
), cards AS (
 SELECT 'card:'||(SELECT min(n) FROM unnest(c.receipt_redeem_ids) n) AS id,c.user_id,COALESCE(u.email,'') AS user_account,
  COALESCE(u.username,'') AS user_name,'card_auto'::text AS source,'balance'::text AS kind,
  COALESCE(c.receipt_paid_amount,c.amount)::text AS amount,
  CASE WHEN c.receipt_paid_amount IS NOT NULL THEN 'CNY' ELSE 'USD' END AS currency,
  CASE WHEN c.receipt_paid_amount IS NOT NULL THEN 'order_amount' ELSE 'credited' END AS amount_basis,c.amount::text AS credited_amount,
  'alipay'::text AS method,''::text AS method_detail,'COMPLETED'::text AS status,NULL::text AS refund_amount,NULL::text AS refund_currency,c.redeemed_at AS recharged_at,COALESCE(c.receipt_paid_amount,c.amount)::text AS ledger_amount
 FROM catfk_orders c LEFT JOIN users u ON u.id=c.user_id
 WHERE c.status='redeemed' AND cardinality(c.receipt_redeem_ids)>0 AND c.redeemed_at >= $1 AND c.redeemed_at < $2
), credits AS (
 SELECT 'redeem:'||r.id AS id,COALESCE(r.used_by,0) AS user_id,COALESCE(u.email,'') AS user_account,
  COALESCE(u.username,'') AS user_name,CASE WHEN r.type='admin_balance' THEN 'admin' ELSE 'redeem' END AS source,
  CASE WHEN r.type='subscription' THEN 'subscription' ELSE 'balance' END AS kind,
  CASE WHEN r.type<>'subscription' THEN r.value::text END AS amount,
  CASE WHEN r.type<>'subscription' THEN 'USD' END AS currency,
  'credited'::text AS amount_basis,CASE WHEN r.type<>'subscription' THEN r.value::text END AS credited_amount,
  'unknown'::text AS method,''::text AS method_detail,'COMPLETED'::text AS status,NULL::text AS refund_amount,NULL::text AS refund_currency,r.used_at AS recharged_at,CASE WHEN r.type<>'subscription' THEN r.value::text END AS ledger_amount
 FROM redeem_codes r LEFT JOIN users u ON u.id=r.used_by
 WHERE r.status='used' AND r.used_at >= $1 AND r.used_at < $2
  AND (r.type IN ('balance','admin_balance') AND r.value>0 OR r.type='subscription' AND r.validity_days>=0)
  AND NOT EXISTS (SELECT 1 FROM payment_orders p WHERE p.recharge_code=r.code AND p.user_id=r.used_by AND p.paid_at IS NOT NULL AND p.order_type IN ('balance','subscription'))
  AND NOT EXISTS (SELECT 1 FROM catfk_orders c WHERE c.user_id=r.used_by AND c.status='redeemed' AND c.receipt_redeem_ids @> ARRAY[r.id])
), all_records AS (
 SELECT * FROM payments UNION ALL SELECT * FROM cards UNION ALL SELECT * FROM credits
)`

const userRechargeQuery = userRechargeRecordsCTE + `, filtered AS (
 SELECT * FROM all_records WHERE ($3::text='' OR strpos(lower(user_account||' '||user_name),lower($3))>0 OR user_id::text=$3)
  AND ($4::text='' OR source=$4) AND ($5::text='' OR method=$5)
)
SELECT json_build_object(
 'items',COALESCE((SELECT json_agg(v ORDER BY recharged_at DESC,id DESC) FROM (
   SELECT * FROM filtered ORDER BY recharged_at DESC,id DESC LIMIT $6 OFFSET $7) v),'[]'::json),
 'total',(SELECT count(*) FROM filtered),
 'unlinked_legacy_card_orders',(SELECT count(*) FROM catfk_orders c LEFT JOIN users u ON u.id=c.user_id
   WHERE c.status='redeemed' AND cardinality(c.receipt_redeem_ids)=0 AND c.redeemed_at >= $1 AND c.redeemed_at < $2
    AND ($3::text='' OR strpos(lower(COALESCE(u.email,'')||' '||COALESCE(u.username,'')),lower($3))>0 OR c.user_id::text=$3))
)`

func (r *channelRepository) ListUserRecharges(ctx context.Context, f service.UserRechargeFilter) (*service.UserRechargePage, error) {
	if err := service.ValidateUserRechargeFilter(&f); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout='7s'; SET LOCAL work_mem='8MB'; SET LOCAL max_parallel_workers_per_gather=0`); err != nil {
		return nil, err
	}
	var raw []byte
	if err = tx.QueryRowContext(ctx, userRechargeQuery, f.From, f.Until, f.Search, f.Source, f.Method, f.PageSize, (f.Page-1)*f.PageSize).Scan(&raw); err != nil {
		return nil, err
	}
	out := &service.UserRechargePage{Page: f.Page, PageSize: f.PageSize, QueriedAt: time.Now().UTC()}
	if err = json.Unmarshal(raw, out); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
