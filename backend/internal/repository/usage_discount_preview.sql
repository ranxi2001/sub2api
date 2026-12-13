-- One group, one closed Beijing calendar day. This query never issues a grant.
WITH target AS (
 SELECT id, rate_multiplier AS g, is_exclusive FROM groups
 WHERE id=$3 AND status='active' AND deleted_at IS NULL AND subscription_type='standard'
), eligible AS (
 SELECT l.user_id, q.wallet_debit AS amount,
        q.debited_user_id=l.user_id AND q.wallet_debit>0 AS proven,
        p.id IS NOT NULL AS pending, l.actual_cost>0 AS positive_quote
 FROM target g JOIN usage_logs l ON l.group_id=g.id AND l.created_at >= $1 AND l.created_at < $2
 JOIN users u ON u.id=l.user_id AND u.role='user' AND u.status='active' AND u.deleted_at IS NULL AND u.subsite_id IS NULL
 JOIN api_keys k ON k.id=l.api_key_id AND k.team_id IS NULL
 LEFT JOIN usage_billing_quotes q ON q.request_id=l.request_id AND q.api_key_id=l.api_key_id
 LEFT JOIN billing_balance_settlements p ON p.request_id=l.request_id AND p.api_key_id=l.api_key_id
 WHERE l.billing_type=0 AND l.subscription_id IS NULL AND q.debited_team_id IS NULL
 AND ((NOT g.is_exclusive AND NOT u.restrict_public_groups) OR EXISTS (
   SELECT 1 FROM user_allowed_groups a WHERE a.user_id=u.id AND a.group_id=g.id))
 AND NOT EXISTS (SELECT 1 FROM agent_usage_settlements s WHERE s.request_id=l.request_id AND s.api_key_id=l.api_key_id AND s.kind='accrual')
), spend AS (
 SELECT user_id, sum(amount) FILTER (WHERE proven) AS spent, count(*) AS samples,
   count(*) FILTER (WHERE proven) AS paid, count(*) FILTER (WHERE pending) AS pending,
   count(*) FILTER (WHERE positive_quote AND NOT coalesce(proven,false) AND NOT pending) AS unproven
 FROM eligible GROUP BY user_id
), population AS (
 SELECT user_id, spent, avg(spent) OVER () AS mean_spend,
        count(*) OVER (ORDER BY spent DESC RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS tie_end
 FROM spend WHERE spent>0
), binned AS (
 SELECT user_id, spent, tie_end, CASE WHEN spent*2 < mean_spend THEN 0 WHEN spent < mean_spend THEN 1
   WHEN spent < 2*mean_spend THEN 2 ELSE 3 END AS bucket FROM population
), ranked AS (
 SELECT user_id, spent, bucket, tie_end, row_number() OVER (ORDER BY spent DESC,user_id) AS r
 FROM binned WHERE spent >= $4::numeric ORDER BY spent DESC,user_id LIMIT $5
), fractions AS (
 -- Both curves share rank 1/5/N weights of 1, 1/2 and 1/10 (N>5).
 SELECT ranked.*,
 CASE WHEN $7::text='linear' THEN (CASE WHEN r<=5 THEN 9-r ELSE 5*($5-5)-4*(r-5) END)
      WHEN r<=5 THEN 4 ELSE $5-5 END AS num,
 CASE WHEN $7::text='linear' THEN (CASE WHEN r<=5 THEN 8 ELSE 10*($5-5) END)
      WHEN r<=5 THEN r+3 ELSE 2*(($5-5)+4*(r-5)) END AS den FROM ranked
), distribution AS (
 -- The curve is illustrative: aggregate nominal rank weights, never grant or procurement data.
 SELECT b.bucket, count(*) AS members, sum(coalesce(round(100.0*f.num/f.den),0)) AS weight
 FROM binned b LEFT JOIN fractions f USING(user_id) GROUP BY b.bucket
), costs AS (
 -- Include temporarily paused accounts; never infer procurement cost from the profit fallback.
 -- Accounts whose configured cost is at or above the group rate (e.g. luna/terra
 -- price-card accounts) do not set the floor and are excluded from the estimate.
 SELECT count(*) AS accounts, count(c) AS known, max(c) FILTER (WHERE c < (SELECT g FROM target)) AS estimate FROM (
  SELECT CASE WHEN jsonb_typeof(a.extra->'cost_multiplier')='number' THEN
    CASE WHEN (a.extra->>'cost_multiplier')::numeric BETWEEN 0 AND 1000000 THEN (a.extra->>'cost_multiplier')::numeric END END AS c
  FROM account_groups ag JOIN accounts a ON a.id=ag.account_id AND a.deleted_at IS NULL WHERE ag.group_id=$3
 ) bindings
), pricing_basis AS (
 SELECT g.id,g.g, CASE WHEN c.accounts>0 AND c.known=c.accounts AND c.estimate>0 AND c.estimate<g.g THEN c.estimate END AS cost
 FROM target g CROSS JOIN costs c
), price_inputs AS (
 -- With d = ($6 / 10000) * num/den, the unrounded price is G*F / (F+(G-F)*d).
 SELECT f.*, b.g, m.rate_multiplier AS manual, b.g*b.cost*10000*den AS numerator,
   b.cost*10000*den+(b.g-b.cost)*$6::numeric*num AS denominator
 FROM fractions f CROSS JOIN pricing_basis b
 LEFT JOIN user_group_rate_multipliers m ON m.group_id=b.id AND m.user_id=f.user_id
), prices AS (
 -- Exact ceiling of the rational quote; do not round the margin or intermediate division.
 SELECT p.*, (div(numerator*10000,denominator)+CASE WHEN mod(numerator*10000,denominator)>0 THEN 1 ELSE 0 END)/10000 AS candidate
 FROM price_inputs p
)
SELECT jsonb_build_object('as_of',statement_timestamp(),'day',($1::timestamptz AT TIME ZONE 'Asia/Shanghai')::date,
 'group_id',g.id,'group_rate',g.g,'min_spend',$4::numeric,'top_n',$5::int,'margin_reduction_bps',$6::int,'algorithm',$7::text,'pricing_basis','sales_gross_margin_rate_v2',
 'can_publish',false,'basis','gross_personal_wallet_debits','accounts',c.accounts,'known_costs',c.known,'configured_floor',c.estimate,
 'samples',coalesce(sum(s.samples),0),'paid',coalesce(sum(s.paid),0),'pending',coalesce(sum(s.pending),0),
 'unproven',coalesce(sum(s.unproven),0),'payers',count(s.spent),'spent',coalesce(sum(s.spent),0),
 'distribution',coalesce((SELECT jsonb_agg(jsonb_build_object('bucket',bucket,'members',members,'weight',weight) ORDER BY bucket) FROM distribution),'[]'::jsonb),
 'rows',coalesce((SELECT jsonb_agg(jsonb_build_object('rank',r,'user_id',user_id,'spent',spent,'bucket',bucket,'tie_end',tie_end,
 'margin_reduction_percent',round($6::numeric*num/(100*den),4),'manual_rate',manual,'estimated_rate',
 CASE WHEN candidate<g AND candidate<coalesce(manual,g) THEN candidate END) ORDER BY r) FROM prices),'[]'::jsonb))
FROM target g CROSS JOIN costs c LEFT JOIN spend s ON true GROUP BY g.id,g.g,c.accounts,c.known,c.estimate
