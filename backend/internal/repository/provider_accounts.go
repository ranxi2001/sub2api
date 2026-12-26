package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// providerMembership resolves the provider of each live account. An explicit
// row wins over the import provenance; see migration 456.
const providerMembership = `
 SELECT m.provider_id, m.account_id FROM provider_accounts m
 JOIN accounts a ON a.id=m.account_id AND a.deleted_at IS NULL
 WHERE m.provider_id IS NOT NULL
 UNION ALL
 SELECT provider_profit_positive_id(a.extra#>>'{provider_binding,provider_id}'), a.id FROM accounts a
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
 COALESCE(a.extra#>>'{provider_binding,key_id}',''),COALESCE(a.extra#>>'{provider_binding,group_name}','')
 FROM (`+providerMembership+`) m JOIN accounts a ON a.id=m.account_id
 WHERE m.provider_id=ANY($1) ORDER BY m.provider_id,a.id`, pq.Array(providerIDs))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var m service.ProviderMember
		if err = rows.Scan(&m.ProviderID, &m.AccountID, &m.Name, &m.Platform, &m.Status, &m.Schedulable, &m.Concurrency, &m.KeyID, &m.RemoteGroup); err != nil {
			return nil, err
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
	if _, err = client.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 937382))", baseURL); err != nil {
		return err
	}
	var live int64
	// FOR KEY SHARE blocks deletion of the provider, not edits to it.
	if err = scanSingleRow(ctx, client, "SELECT id FROM mature_providers WHERE id=$1 FOR KEY SHARE", []any{providerID}, &live); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrMatureProviderNotFound
		}
		return err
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

// FindProviderKeyAccount compares digests so a plaintext key never becomes a
// query argument that could reach a statement log.
func (r *accountRepository) FindProviderKeyAccount(ctx context.Context, baseURL, apiKey string) (*service.ProviderKeyMatch, error) {
	base := strings.TrimRight(baseURL, "/")
	var match service.ProviderKeyMatch
	err := scanSingleRow(ctx, r.providerExecutor(ctx), `SELECT a.id,COALESCE(m.provider_id,0) FROM accounts a
 LEFT JOIN (`+providerMembership+`) m ON m.account_id=a.id
 WHERE a.deleted_at IS NULL AND rtrim(a.credentials->>'base_url','/')=ANY($1)
 AND encode(sha256(convert_to(btrim(a.credentials->>'api_key'),'UTF8')),'hex')=$2
 ORDER BY a.id LIMIT 1`, []any{pq.Array([]string{base, base + "/v1"}), service.ProviderKeyDigest(apiKey)}, &match.AccountID, &match.ProviderID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &match, nil
}

func (r *accountRepository) AttachProviderAccount(ctx context.Context, providerID, accountID int64) error {
	_, err := r.providerExecutor(ctx).ExecContext(ctx, `INSERT INTO provider_accounts(account_id,provider_id) VALUES($1,$2)
 ON CONFLICT (account_id) DO UPDATE SET provider_id=EXCLUDED.provider_id,updated_at=NOW()`, accountID, providerID)
	return err
}

// DetachProviderAccount leaves a row without a provider, otherwise the import
// provenance would put the account back.
func (r *accountRepository) DetachProviderAccount(ctx context.Context, providerID, accountID int64) error {
	result, err := r.providerExecutor(ctx).ExecContext(ctx, `INSERT INTO provider_accounts(account_id,provider_id)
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
	return nil
}
