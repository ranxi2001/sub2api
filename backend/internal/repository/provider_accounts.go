package repository

import (
	"context"
	"database/sql"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// providerMembership resolves the provider of each live account. An explicit
// row wins over the import provenance; see migration 457.
const providerMembership = `
 SELECT m.provider_id, m.account_id FROM provider_accounts m
 JOIN accounts a ON a.id=m.account_id AND a.deleted_at IS NULL
 WHERE m.provider_id IS NOT NULL
 UNION ALL
 SELECT p.id, a.id FROM accounts a
 JOIN mature_providers p ON p.id=provider_profit_positive_id(a.extra#>>'{provider_binding,provider_id}')
 WHERE a.deleted_at IS NULL AND a.extra ? 'provider_binding'
 AND NOT EXISTS (SELECT 1 FROM provider_accounts m WHERE m.account_id=a.id)`

func (r *accountRepository) ListProviderAccountLimits(ctx context.Context) (out []service.ProviderAccountLimit, err error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT m.account_id,p.id,p.max_concurrency
 FROM mature_providers p JOIN (`+providerMembership+`) m ON m.provider_id=p.id
 WHERE p.max_concurrency IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var l service.ProviderAccountLimit
		if err = rows.Scan(&l.AccountID, &l.ProviderID, &l.Limit); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *accountRepository) ListProviderMembers(ctx context.Context, providerIDs []int64) (out []service.ProviderMember, err error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT m.provider_id,a.id,a.name,a.platform,a.status,a.schedulable,a.concurrency,
 COALESCE(a.extra#>>'{provider_binding,key_id}',''),
 CASE WHEN p.auth_mode='key' THEN '' ELSE COALESCE(a.extra#>>'{provider_binding,group_name}','') END,
 a.priority, ARRAY(SELECT ag.group_id FROM account_groups ag WHERE ag.account_id=a.id ORDER BY ag.group_id),
 COALESCE(a.extra->'provider_hold' <> 'null'::jsonb, false), pa.observation,
 a.type, COALESCE(a.credentials->>'base_url',''), COALESCE(a.credentials#>>'{api_base_urls,chat_completions}',''),
 COALESCE(encode(sha256(convert_to(NULLIF(a.credentials->>'api_key','') || chr(10) || p.base_url,'UTF8')),'hex'),''),
 COALESCE(a.credentials->>'api_protocol',''),p.base_url
 FROM (`+providerMembership+`) m JOIN accounts a ON a.id=m.account_id
 LEFT JOIN provider_accounts pa ON pa.account_id=a.id
 JOIN mature_providers p ON p.id=m.provider_id
 WHERE m.provider_id=ANY($1) ORDER BY m.provider_id,a.id`, pq.Array(providerIDs))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var m service.ProviderMember
		var observation []byte
		var accountType, base, chat, digest, protocol, providerBase string
		if err = rows.Scan(&m.ProviderID, &m.AccountID, &m.Name, &m.Platform, &m.Status, &m.Schedulable, &m.Concurrency,
			&m.KeyID, &m.RemoteGroup, &m.Priority, pq.Array(&m.GroupIDs), &m.ProviderHeld, &observation, &accountType, &base, &chat, &digest, &protocol, &providerBase); err != nil {
			return nil, err
		}
		if len(observation) != 0 {
			account := &service.Account{Type: accountType, Platform: m.Platform, Credentials: providerAddressCredentials(base, chat, protocol)}
			m.Observation = readProviderObservation(observation, account, providerBase, digest)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ProviderAccountTransaction commits an account together with its membership.
// The advisory lock stops two imports from adding the same key twice.
func (r *accountRepository) ProviderAccountTransaction(ctx context.Context, providerID int64, baseURL string, fn func(context.Context) error) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	var submittedRoot string
	if baseURL != "" {
		submittedRoot, err = service.ProviderSiteRoot(baseURL)
		if err != nil {
			return err
		}
		if _, err = client.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 937382))", submittedRoot); err != nil {
			return err
		}
	}
	var savedBaseURL string
	// Membership changes and hold changes serialize on the provider row.
	if err = scanSingleRow(ctx, client, "SELECT base_url FROM mature_providers WHERE id=$1 FOR NO KEY UPDATE", []any{providerID}, &savedBaseURL); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrMatureProviderNotFound
		}
		return err
	}
	if submittedRoot != "" {
		currentRoot, err := service.ProviderSiteRoot(savedBaseURL)
		if err != nil || currentRoot != submittedRoot {
			return service.ErrMatureProviderConflict
		}
	}
	if err = fn(dbent.NewTxContext(ctx, tx)); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *accountRepository) providerExecutor(ctx context.Context) sqlExecutor {
	if tx := dbent.TxFromContext(ctx); tx != nil {
		return tx.Client()
	}
	return r.sql
}

func providerAddressCredentials(base, chat, protocol string) map[string]any {
	return map[string]any{
		"base_url": base, "api_protocol": protocol,
		"api_base_urls": map[string]any{service.APIProtocolChatCompletions: chat},
	}
}

// Compare digests so a plaintext key never becomes a SQL query argument.
func (r *accountRepository) findProviderKeyMatches(ctx context.Context, baseURL, apiKey, platform string) ([]service.ProviderKeyMatch, error) {
	root, err := service.ProviderSiteRoot(baseURL)
	if err != nil {
		return nil, err
	}
	query := `SELECT a.id,COALESCE(m.provider_id,0),a.platform,a.type,COALESCE(a.credentials->>'api_protocol',''),
 COALESCE(a.credentials->>'base_url',''), COALESCE(a.credentials#>>'{api_base_urls,chat_completions}','')
 FROM accounts a LEFT JOIN (` + providerMembership + `) m ON m.account_id=a.id
 WHERE a.deleted_at IS NULL AND a.type IN ('apikey','gateway') AND ($2='' OR a.platform=$2)
 AND encode(sha256(convert_to(btrim(a.credentials->>'api_key'),'UTF8')),'hex')=$1
 ORDER BY a.id`
	if dbent.TxFromContext(ctx) != nil && platform != "" {
		query += " FOR UPDATE OF a"
	}
	rows, err := r.providerExecutor(ctx).QueryContext(ctx, query, service.ProviderKeyDigest(apiKey), platform)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var matches []service.ProviderKeyMatch
	for rows.Next() {
		var match service.ProviderKeyMatch
		var base, chat, accountType, protocol string
		if err := rows.Scan(&match.AccountID, &match.ProviderID, &match.Platform, &accountType, &protocol, &base, &chat); err != nil {
			return nil, err
		}
		account := &service.Account{Platform: match.Platform, Type: accountType, Credentials: providerAddressCredentials(base, chat, protocol)}
		if candidate, err := service.ProviderAccountSiteRoot(account); err == nil && candidate == root {
			matches = append(matches, match)
		}
	}
	return matches, rows.Err()
}

func (r *accountRepository) FindProviderKeyAccount(ctx context.Context, baseURL, apiKey, platform string) (*service.ProviderKeyMatch, error) {
	matches, err := r.findProviderKeyMatches(ctx, baseURL, apiKey, platform)
	if err != nil || len(matches) == 0 {
		return nil, err
	}
	return &matches[0], nil
}

func (r *accountRepository) FindProviderKeyPlatforms(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	matches, err := r.findProviderKeyMatches(ctx, baseURL, apiKey, "")
	platforms := make([]string, 0, len(matches))
	for _, match := range matches {
		platforms = append(platforms, match.Platform)
	}
	return platforms, err
}

func (r *accountRepository) AttachProviderAccount(ctx context.Context, providerID, accountID int64) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		return r.ProviderAccountTransaction(ctx, providerID, "", func(ctx context.Context) error {
			return r.AttachProviderAccount(ctx, providerID, accountID)
		})
	}
	client := tx.Client()
	hold, err := lockProviderForMembershipChange(ctx, client, providerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrMatureProviderNotFound
		}
		return err
	}
	var live, owner int64
	if err := scanSingleRow(ctx, client, "SELECT id FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", []any{accountID}, &live); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrAccountNotFound
		}
		return err
	}
	err = scanSingleRow(ctx, client, `SELECT COALESCE(provider_id,0) FROM (`+providerMembership+`) m WHERE account_id=$1`, []any{accountID}, &owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if owner != 0 && owner != providerID {
		return service.ErrProviderAccountElsewhere
	}
	_, err = client.ExecContext(ctx, `INSERT INTO provider_accounts(account_id,provider_id) VALUES($1,$2)
 ON CONFLICT (account_id) DO UPDATE SET provider_id=EXCLUDED.provider_id,updated_at=NOW()`, accountID, providerID)
	if err == nil && hold.Valid {
		var changed []int64
		changed, err = writeProviderAccountHold(ctx, client, []int64{accountID}, &hold.String)
		r.syncProviderHoldAccountsAfterCommit(ctx, changed)
	}
	return err
}

// DetachProviderAccount leaves a row without a provider, otherwise the import
// provenance would put the account back.
func (r *accountRepository) DetachProviderAccount(ctx context.Context, providerID, accountID int64) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		err := r.ProviderAccountTransaction(ctx, providerID, "", func(ctx context.Context) error {
			return r.DetachProviderAccount(ctx, providerID, accountID)
		})
		if errors.Is(err, service.ErrMatureProviderNotFound) {
			return service.ErrAccountNotFound
		}
		return err
	}
	client := tx.Client()
	if _, err := lockProviderForMembershipChange(ctx, client, providerID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrAccountNotFound
		}
		return err
	}
	result, err := client.ExecContext(ctx, `INSERT INTO provider_accounts(account_id,provider_id)
 SELECT m.account_id,NULL FROM (`+providerMembership+`) m WHERE m.account_id=$1 AND m.provider_id=$2
 ON CONFLICT (account_id) DO UPDATE SET provider_id=NULL,updated_at=NOW()`, accountID, providerID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return service.ErrAccountNotFound
	}
	changed, err := writeProviderAccountHold(ctx, client, []int64{accountID}, nil)
	r.syncProviderHoldAccountsAfterCommit(ctx, changed)
	return err
}
