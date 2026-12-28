-- Same amount and daily boundary as Usage > User ranking (sort by actual_cost).
-- Aggregate each usage row once. Invoice timing never changes the ranking.
WITH group_spend AS (
 SELECT user_id, group_id, sum(actual_cost) AS spent, count(*) AS requests,
        min(rate_multiplier) AS min_rate, max(rate_multiplier) AS max_rate
 FROM usage_logs WHERE created_at >= $1 AND created_at < $2
 GROUP BY user_id, group_id
), spend AS (
 SELECT user_id, sum(spent) AS spent, sum(requests) AS requests
 FROM group_spend GROUP BY user_id
), population AS (
 SELECT user_id, spent, avg(spent) OVER () AS mean_spend,
        count(*) OVER (ORDER BY spent DESC RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS tie_end
 FROM spend WHERE spent>0
), binned AS (
 SELECT user_id, spent, tie_end, CASE WHEN spent*2 < mean_spend THEN 0 WHEN spent < mean_spend THEN 1
   WHEN spent < 2*mean_spend THEN 2 ELSE 3 END AS bucket FROM population
), ranked AS (
 SELECT user_id, spent, bucket, tie_end, u.restrict_public_groups, row_number() OVER (ORDER BY spent DESC,user_id) AS r
 FROM binned JOIN users u ON u.id=user_id
 WHERE u.role='user' AND u.status='active' AND u.deleted_at IS NULL AND u.subsite_id IS NULL
   AND spent >= $3::numeric ORDER BY spent DESC,user_id LIMIT $4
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
 -- Keep equal-cost accounts. Only above-price accounts are excluded from the estimate.
 SELECT g.id AS group_id, g.name AS group_name, g.rate_multiplier AS g, g.is_exclusive,
   coalesce(($7::jsonb ->> g.id::text)::int, $5::int) AS cap,
   count(b.account_id) AS accounts,
   count(b.c) AS known,
   max(b.c) FILTER (WHERE b.c <= g.rate_multiplier) AS estimate
 FROM groups g
 LEFT JOIN LATERAL (
  SELECT a.id AS account_id,
    CASE WHEN jsonb_typeof(a.extra->'cost_multiplier')='number' THEN
      CASE WHEN (a.extra->>'cost_multiplier')::numeric BETWEEN 0 AND 1000000 THEN (a.extra->>'cost_multiplier')::numeric END END AS c
  FROM account_groups ag JOIN accounts a ON a.id=ag.account_id AND a.deleted_at IS NULL WHERE ag.group_id=g.id
 ) b ON true
 WHERE g.status='active' AND g.deleted_at IS NULL AND g.subscription_type='standard'
 GROUP BY g.id, g.name, g.rate_multiplier, g.is_exclusive
), pricing_basis AS (
 SELECT costs.*,
   CASE WHEN accounts>0 AND known=accounts AND estimate>0 AND estimate<g THEN estimate END AS cost
 FROM costs
), price_inputs AS (
 -- With d = (cap / 10000) * num/den, the unrounded price is G*F / (F+(G-F)*d).
 SELECT f.r, f.user_id, b.group_id, coalesce(gs.spent,0) AS group_spent, gs.min_rate, gs.max_rate,
   round(b.cap::numeric*f.num/(100*f.den),4) AS reduction,
   b.group_name, b.g, b.accounts, b.known, b.estimate, m.rate_multiplier AS manual, d.rate AS live_rate,
   b.g*b.cost*10000*f.den AS numerator,
   b.cost*10000*f.den+(b.g-b.cost)*b.cap::numeric*f.num AS denominator
 FROM fractions f
 JOIN pricing_basis b ON ((NOT b.is_exclusive AND NOT f.restrict_public_groups) OR EXISTS (
   SELECT 1 FROM user_allowed_groups a WHERE a.user_id=f.user_id AND a.group_id=b.group_id))
 LEFT JOIN group_spend gs ON gs.user_id=f.user_id AND gs.group_id=b.group_id
 LEFT JOIN user_group_rate_multipliers m ON m.group_id=b.group_id AND m.user_id=f.user_id
 LEFT JOIN usage_discount_grants d ON d.user_id=f.user_id AND d.group_id=b.group_id AND d.base_rate=b.g
   AND d.starts_at<=statement_timestamp() AND d.ends_at>statement_timestamp() AND d.rate<coalesce(m.rate_multiplier,b.g)
), prices AS (
 -- Exact ceiling of the rational quote; do not round the margin or intermediate division.
 SELECT p.*, CASE WHEN denominator>0 THEN
   (div(numerator*10000,denominator)+CASE WHEN mod(numerator*10000,denominator)>0 THEN 1 ELSE 0 END)/10000 END AS candidate
 FROM price_inputs p
), row_groups AS (
 SELECT user_id, jsonb_agg(jsonb_build_object('group_id',group_id,'group_name',group_name,
   'group_rate',g,'floor',CASE WHEN known=accounts THEN estimate END,'accounts',accounts,'known_costs',known,
   'group_spent',group_spent,'min_rate',min_rate,'max_rate',max_rate,'margin_reduction_percent',reduction,
   'manual_rate',manual,'live_rate',live_rate,'estimated_rate',
   CASE WHEN candidate<g AND candidate<coalesce(manual,g) THEN candidate END)
   ORDER BY group_spent DESC, group_id) AS groups
 FROM prices GROUP BY user_id
)
SELECT jsonb_build_object('as_of',statement_timestamp(),'day',($1::timestamptz AT TIME ZONE 'Asia/Shanghai')::date,
 'start_at',$1::timestamptz,'end_at',$2::timestamptz,
 'min_spend',$3::numeric,'top_n',$4::int,'margin_reduction_bps',$5::int,'algorithm',$6::text,'pricing_basis','sales_gross_margin_rate_v2',
 'can_publish',false,'basis','usage_actual_cost',
 'requests',coalesce((SELECT sum(requests) FROM spend),0),
 'payers',(SELECT count(*) FROM spend WHERE spent>0),'spent',coalesce((SELECT sum(spent) FROM spend),0),
 'distribution',coalesce((SELECT jsonb_agg(jsonb_build_object('bucket',bucket,'members',members,'weight',weight) ORDER BY bucket) FROM distribution),'[]'::jsonb),
 'rows',coalesce((SELECT jsonb_agg(jsonb_build_object('rank',f.r,'user_id',f.user_id,'spent',f.spent,'bucket',f.bucket,'tie_end',f.tie_end,
 'margin_reduction_percent',round($5::numeric*f.num/(100*f.den),4),
 'groups',coalesce(rg.groups,'[]'::jsonb)) ORDER BY f.r)
 FROM fractions f LEFT JOIN row_groups rg USING(user_id)),'[]'::jsonb))
