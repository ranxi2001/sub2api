package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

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
	// Multi-protocol accounts can have no single routing URL. Their configured
	// recharge endpoint is still usable with a corroborating supplier name.
	// Retain only base_url in memory; the matcher rejects credential-bearing URLs.
	var configured []byte
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(jsonb_agg(c.value || jsonb_build_object('cost_endpoint',
		CASE WHEN a.type IN ('apikey','upstream') AND a.parent_account_id IS NULL THEN a.credentials->>'base_url' END)), '[]'::jsonb)
		FROM jsonb_array_elements($1::jsonb) c(value) JOIN accounts a ON a.id=(c.value->>'id')::bigint`, string(raw)).Scan(&configured)
	if err != nil {
		return nil, err
	}
	return channelCostOptionsFromAccounts(configured)
}

func channelCostOptionsFromAccounts(raw []byte) ([]service.ChannelCostOption, error) {
	var accounts []struct {
		ID           int64  `json:"id"`
		Key          string `json:"key"`
		Name         string `json:"name"`
		ChannelName  string `json:"channel_name"`
		URLKey       string `json:"url_key"`
		CostEndpoint string `json:"cost_endpoint"`
		Deleted      bool   `json:"deleted"`
	}
	if err := json.Unmarshal(raw, &accounts); err != nil {
		return nil, err
	}
	// A partially bound supplier must not be counted as only its bound account.
	// This is a recharge-picker classification only: a name prefix AND the same
	// safe endpoint as an existing channel member are required. It never writes
	// bindings or changes the ownership/cost basis used by profit reports.
	anchors := make(map[string]map[string]string)
	for _, a := range accounts {
		endpoint := channelCostEndpointKey(a.CostEndpoint)
		if endpoint == "" {
			endpoint = channelCostEndpointKey(a.URLKey)
		}
		if a.Deleted || endpoint == "" || !strings.HasPrefix(a.Key, "channel:") || a.ChannelName == "" {
			continue
		}
		if anchors[endpoint] == nil {
			anchors[endpoint] = make(map[string]string)
		}
		anchors[endpoint][a.Key] = a.ChannelName
	}
	groups := make(map[string]service.ChannelCostOption)
	for _, a := range accounts {
		if a.Deleted {
			continue
		}
		key, name := a.Key, a.ChannelName
		if !strings.HasPrefix(key, "channel:") {
			endpoint := channelCostEndpointKey(a.CostEndpoint)
			if endpoint == "" {
				endpoint = a.URLKey
			}
			if endpoint == "" {
				endpoint = a.Key
			}
			if channelKey, channelName := matchChannelCostSupplier(a.Name, anchors[channelCostEndpointKey(endpoint)]); channelKey != "" {
				key, name = channelKey, channelName
			}
		}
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

var channelCostProviderSuffix = regexp.MustCompile(`\s*\(#[0-9]+\)$`)

func channelCostEndpointKey(raw string) string {
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, "?#\\") {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if site := service.ProviderProfitSiteKey(raw); site != "" {
		return site
	}
	// Keep tenant paths, HTTP/HTTPS and non-root endpoints distinct.
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/")
}

func matchChannelCostSupplier(accountName string, candidates map[string]string) (string, string) {
	accountName = strings.ToLower(strings.TrimSpace(accountName))
	best, key, name := 0, "", ""
	ambiguous := false
	for candidateKey, candidateName := range candidates {
		label := strings.ToLower(strings.TrimSpace(channelCostProviderSuffix.ReplaceAllString(candidateName, "")))
		if label == "" || !strings.HasPrefix(accountName, label) {
			continue
		}
		rest := strings.TrimPrefix(accountName, label)
		if rest != "" {
			boundary, _ := utf8.DecodeRuneInString(rest)
			if !strings.ContainsRune("-_ /|:：（(【[", boundary) {
				continue
			}
		}
		if len(label) > best {
			best, key, name, ambiguous = len(label), candidateKey, candidateName, false
		} else if len(label) == best {
			ambiguous = true
		}
	}
	if ambiguous {
		return "", ""
	}
	return key, name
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
