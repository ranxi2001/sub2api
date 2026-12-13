-- Site-wide ranking over one closed Beijing calendar day. This query never issues a grant.
-- Spend is aggregated across every active standard group; the estimated rate is
-- then priced per group the ranked user actually spent in, using that group's floor.
WITH eligible AS (
 SELECT l.user_id, l.group_id, q.wallet_debit AS amount,
        q.debited_user_id=l.user_id AND q.wallet_debit>0 AS proven,
        p.id IS NOT NULL AS pending, l.actual_cost>0 AS positive_quote
 FROM usage_logs l
 JOIN groups g ON g.id=l.group_id AND g.status='active' AND g.deleted_at IS NULL AND g.subscription_type='standard'
 JOIN users u ON u.id=l.user_id AND u.role='user' AND u.status='active' AND u.deleted_at IS NULL AND u.subsite_id IS NULL
 JOIN api_keys k ON k.id=l.api_key_id AND k.team_id IS NULL
 LEFT JOIN usage_billing_quotes q ON q.request_id=l.request_id AND q.api_key_id=l.api_key_id
 LEFT JOIN billing_balance_settlements p ON p.request_id=l.request_id AND p.api_key_id=l.api_key_id
 WHERE l.created_at >= $1 AND l.created_at < $2
 AND l.billing_type=0 AND l.subscription_id IS NULL AND q.debited_team_id IS NULL
 AND ((NOT g.is_exclusive AND NOT u.restrict_public_groups) OR EXISTS (
   SELECT 1 FROM user_allowed_groups a WHERE a.user_id=u.id AND a.group_id=g.id))
 AND NOT EXISTS (SELECT 1 FROM agent_usage_settlements s WHERE s.request_id=l.request_id AND s.api_key_id=l.api_key_id AND s.kind='accrual')
), spend AS (
 SELECT user_id, sum(amount) FILTER (WHERE proven) AS spent, count(*) AS samples,
   count(*) FILTER (WHERE proven) AS paid, count(*) FILTER (WHERE pending) AS pending,
   count(*) FILTER (WHERE positive_quote AND NOT coalesce(proven,false) AND NOT pending) AS unproven
 FROM eligible GROUP BY user_id
), group_spend AS (
 SELECT user_id, group_id, sum(amount) AS spent
 FROM eligible WHERE proven GROUP BY user_id, group_id
), population AS (
 SELECT user_id, spent, avg(spent) OVER () AS mean_spend,
        count(*) OVER (ORDER BY spent DESC RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS tie_end
 FROM spend WHERE spent>0
), binned AS (
 SELECT user_id, spent, tie_end, CASE WHEN spent*2 < mean_spend THEN 0 WHEN spent < mean_spend THEN 1
   WHEN spent < 2*mean_spend THEN 2 ELSE 3 END AS bucket FROM population
), ranked AS (
 SELECT user_id, spent, bucket, tie_end, row_number() OVER (ORDER BY spent DESC,user_id) AS r
 FROM binned WHERE spent >= $3::numeric ORDER BY spent DESC,user_id LIMIT $4
), fractions AS (
 -- Both curves share rank 1/5/N weights of 1, 1/2 and 1/10 (N>5).
 SELECT ranked.*,
 CASE WHEN $6::text='linear' THEN (CASE WHEN r<=5 THEN 9-r ELSE 5*($4-5)-4*(r-5) END)
      WHEN r<=5 THEN 4 ELSE $4-5 END AS num,
 CASE WHEN $6::text='linear' THEN (CASE WHEN r<=5 THEN 8 ELSE 10*($4-5) END)
      WHEN r<=5 THEN r+3 ELSE 2*(($4-5)+4*(r-5)) END AS den FROM ranked
), distribution AS (
 -- The curve is illustrative: aggregate nominal rank weights, never grant or procurement data.
 SELECT b.bucket, count(*) AS members, sum(coalesce(round(100.0*f.num/f.den),0)) AS weight
 FROM binned b LEFT JOIN fractions f USING(user_id) GROUP BY b.bucket
), costs AS (
 -- Per-group floor. Include temporarily paused accounts; never infer procurement
 -- cost from the profit fallback. Accounts whose configured cost is at or above
 -- the group rate (e.g. luna/terra price-card accounts) do not set the floor.
 SELECT g.id AS group_id, g.name AS group_name, g.rate_multiplier AS g,
   count(b.account_id) AS accounts,
   count(b.c) AS known,
   max(b.c) FILTER (WHERE b.c < g.rate_multiplier) AS estimate
 FROM groups g
 JOIN (SELECT DISTINCT group_id FROM group_spend gs JOIN ranked r USING(user_id)) landed ON landed.group_id=g.id
 LEFT JOIN LATERAL (
  SELECT a.id AS account_id,
    CASE WHEN jsonb_typeof(a.extra->'cost_multiplier')='number' THEN
      CASE WHEN (a.extra->>'cost_multiplier')::numeric BETWEEN 0 AND 1000000 THEN (a.extra->>'cost_multiplier')::numeric END END AS c
  FROM account_groups ag JOIN accounts a ON a.id=ag.account_id AND a.deleted_at IS NULL WHERE ag.group_id=g.id
 ) b ON true
 GROUP BY g.id, g.name, g.rate_multiplier
), pricing_basis AS (
 SELECT group_id, group_name, g, accounts, known, estimate,
   CASE WHEN accounts>0 AND known=accounts AND estimate>0 AND estimate<g THEN estimate END AS cost
 FROM costs
), price_inputs AS (
 -- With d = ($5 / 10000) * num/den, the unrounded price is G*F / (F+(G-F)*d).
 SELECT f.r, f.user_id, gs.group_id, gs.spent AS group_spent,
   b.group_name, b.g, b.accounts, b.known, b.estimate, m.rate_multiplier AS manual,
   b.g*b.cost*10000*f.den AS numerator,
   b.cost*10000*f.den+(b.g-b.cost)*$5::numeric*f.num AS denominator
 FROM fractions f
 JOIN group_spend gs ON gs.user_id=f.user_id
 JOIN pricing_basis b ON b.group_id=gs.group_id
 LEFT JOIN user_group_rate_multipliers m ON m.group_id=b.group_id AND m.user_id=f.user_id
), prices AS (
 -- Exact ceiling of the rational quote; do not round the margin or intermediate division.
 SELECT p.*, CASE WHEN denominator>0 THEN
   (div(numerator*10000,denominator)+CASE WHEN mod(numerator*10000,denominator)>0 THEN 1 ELSE 0 END)/10000 END AS candidate
 FROM price_inputs p
), row_groups AS (
 SELECT user_id, jsonb_agg(jsonb_build_object('group_id',group_id,'group_name',group_name,
   'group_rate',g,'floor',CASE WHEN known=accounts THEN estimate END,'accounts',accounts,'known_costs',known,
   'group_spent',group_spent,'manual_rate',manual,'estimated_rate',
   CASE WHEN candidate<g AND candidate<coalesce(manual,g) THEN candidate END)
   ORDER BY group_spent DESC, group_id) AS groups
 FROM prices GROUP BY user_id
)
SELECT jsonb_build_object('as_of',statement_timestamp(),'day',($1::timestamptz AT TIME ZONE 'Asia/Shanghai')::date,
 'min_spend',$3::numeric,'top_n',$4::int,'margin_reduction_bps',$5::int,'algorithm',$6::text,'pricing_basis','sales_gross_margin_rate_v2',
 'can_publish',false,'basis','gross_personal_wallet_debits',
 'samples',coalesce((SELECT sum(samples) FROM spend),0),'paid',coalesce((SELECT sum(paid) FROM spend),0),
 'pending',coalesce((SELECT sum(pending) FROM spend),0),'unproven',coalesce((SELECT sum(unproven) FROM spend),0),
 'payers',(SELECT count(*) FROM spend WHERE spent>0),'spent',coalesce((SELECT sum(spent) FROM spend),0),
 'distribution',coalesce((SELECT jsonb_agg(jsonb_build_object('bucket',bucket,'members',members,'weight',weight) ORDER BY bucket) FROM distribution),'[]'::jsonb),
 'rows',coalesce((SELECT jsonb_agg(jsonb_build_object('rank',f.r,'user_id',f.user_id,'spent',f.spent,'bucket',f.bucket,'tie_end',f.tie_end,
 'margin_reduction_percent',round($5::numeric*f.num/(100*f.den),4),
 'groups',coalesce(rg.groups,'[]'::jsonb)) ORDER BY f.r)
 FROM fractions f LEFT JOIN row_groups rg USING(user_id)),'[]'::jsonb))
