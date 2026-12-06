package repository

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Callers hold the allocation advisory lock and candidate proxy row locks in
// the same transaction. Recording and selection use one database clock sample,
// so a request waiting across midnight belongs to the day it actually selects.
func selectAndRecordInitialOAuthProxy(ctx context.Context, client *dbent.Client, proxies []*dbent.Proxy) (int64, error) {
	var ids []int64
	var ips []string
	now := time.Now()
	for _, p := range proxies {
		if !service.IsInitialStaticProxy(proxyEntityToService(p), now) {
			continue
		}
		ip, err := netip.ParseAddr(strings.TrimSpace(p.Host))
		if err != nil {
			return 0, err
		}
		ids = append(ids, p.ID)
		ips = append(ips, ip.Unmap().String())
	}
	if len(ids) == 0 {
		return 0, fmt.Errorf("OAuth initial proxy pool has no valid active member; direct fallback is disabled")
	}
	rows, err := client.QueryContext(ctx, `WITH candidates AS (
 SELECT * FROM unnest($1::bigint[], $2::inet[]) AS c(id, ip)
 ), day AS MATERIALIZED (
 SELECT (clock_timestamp() AT TIME ZONE 'Asia/Shanghai')::date AS today
 ), chosen AS MATERIALIZED (
 SELECT c.id,c.ip,day.today FROM candidates c CROSS JOIN day
 LEFT JOIN oauth_initial_proxy_daily_usage u ON u.ip=c.ip AND u.usage_date=day.today
 LEFT JOIN (SELECT proxy_id,COUNT(*) n FROM accounts WHERE deleted_at IS NULL AND proxy_id=ANY($1) GROUP BY proxy_id) a ON a.proxy_id=c.id
 LEFT JOIN (SELECT proxy_id,COUNT(*) n FROM oauth_initial_proxy_reservations WHERE expires_at>clock_timestamp() AND proxy_id=ANY($1) GROUP BY proxy_id) r ON r.proxy_id=c.id
 ORDER BY (u.ip IS NOT NULL),
 CASE WHEN u.ip IS NULL THEN 0 ELSE COALESCE(a.n,0) END,
 CASE WHEN u.ip IS NULL THEN 0 ELSE COALESCE(r.n,0) END,random() LIMIT 1
 ), recorded AS (
 INSERT INTO oauth_initial_proxy_daily_usage AS u(ip,usage_date,usage_count)
 SELECT ip,today,1 FROM chosen
 ON CONFLICT(ip) DO UPDATE SET usage_date=EXCLUDED.usage_date,
 usage_count=CASE WHEN u.usage_date=EXCLUDED.usage_date THEN u.usage_count+1 ELSE 1 END
 RETURNING ip
 ) SELECT chosen.id FROM chosen JOIN recorded USING(ip)`, pq.Array(ids), pq.Array(ips))
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("OAuth initial proxy allocation failed; direct fallback is disabled")
	}
	var id int64
	if err = rows.Scan(&id); err != nil {
		return 0, err
	}
	return id, rows.Err()
}

// Counts are attached only to the requested list page/catalog. Non-IP proxies
// have no automatic static-IP usage. Duplicate entries for one IP share a count.
func (r *proxyRepository) initialOAuthDailyCounts(ctx context.Context, proxies []*dbent.Proxy) (map[int64]int64, error) {
	byIP := map[string][]int64{}
	var ips []string
	for _, p := range proxies {
		ip, err := netip.ParseAddr(strings.TrimSpace(p.Host))
		// Interface-scoped addresses are valid netip values but PostgreSQL inet
		// cannot represent their zone. They are not eligible static pool IPs.
		if err != nil || ip.Zone() != "" {
			continue
		}
		key := ip.Unmap().String()
		if _, ok := byIP[key]; !ok {
			ips = append(ips, key)
		}
		byIP[key] = append(byIP[key], p.ID)
	}
	counts := map[int64]int64{}
	if len(ips) == 0 {
		return counts, nil
	}
	rows, err := r.client.QueryContext(ctx, `SELECT host(ip),usage_count FROM oauth_initial_proxy_daily_usage
 WHERE ip=ANY($1::inet[]) AND usage_date=(clock_timestamp() AT TIME ZONE 'Asia/Shanghai')::date`, pq.Array(ips))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var ip string
		var n int64
		if err = rows.Scan(&ip, &n); err != nil {
			return nil, err
		}
		for _, id := range byIP[ip] {
			counts[id] = n
		}
	}
	return counts, rows.Err()
}
