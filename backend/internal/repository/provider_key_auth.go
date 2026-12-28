package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const providerObservationIdentityColumns = `a.platform,a.type,
 COALESCE(a.credentials->>'base_url',''),COALESCE(a.credentials#>>'{api_base_urls,chat_completions}',''),
 COALESCE(encode(sha256(convert_to(NULLIF(a.credentials->>'api_key','') || chr(10) || $2,'UTF8')),'hex'),''),
 COALESCE(a.credentials->>'api_protocol','')`

func providerObservationAddressMatches(account *service.Account, providerBase string) bool {
	root, err := service.ProviderSiteRoot(providerBase)
	accountRoot, accountErr := service.ProviderAccountSiteRoot(account)
	return err == nil && accountErr == nil && root == accountRoot
}

func readProviderObservation(raw []byte, account *service.Account, providerBase, digest string) *service.ProviderKeyObservation {
	if len(raw) == 0 || digest == "" || !providerObservationAddressMatches(account, providerBase) {
		return nil
	}
	observation, err := service.UnmarshalProviderKeyObservation(raw)
	if err != nil || observation.KeyDigest != digest {
		return nil
	}
	return &observation
}

func (r *accountRepository) ListProviderAccountCandidates(ctx context.Context) ([]service.ProviderAccountCandidate, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT a.id,a.name,a.platform,a.type,COALESCE(a.credentials->>'api_protocol',''),
 COALESCE(a.credentials->>'base_url',''), COALESCE(a.credentials#>>'{api_base_urls,chat_completions}','')
 FROM accounts a LEFT JOIN (`+providerMembership+`) m ON m.account_id=a.id
 LEFT JOIN mature_providers p ON p.id=m.provider_id
 WHERE a.deleted_at IS NULL AND a.type IN ('apikey','gateway') AND p.id IS NULL ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []service.ProviderAccountCandidate
	for rows.Next() {
		var candidate service.ProviderAccountCandidate
		if err := rows.Scan(&candidate.AccountID, &candidate.Name, &candidate.Platform, &candidate.Type, &candidate.Protocol, &candidate.BaseURL, &candidate.ChatURL); err != nil {
			return nil, err
		}
		out = append(out, candidate)
	}
	return out, rows.Err()
}

func (r *accountRepository) ListProviderRefreshTargets(ctx context.Context, providerID int64) ([]service.ProviderRefreshTarget, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT m.account_id,COALESCE(pa.chosen_group,''),pa.chosen_rate,COALESCE(pa.chosen_key_digest,'')
 FROM (`+providerMembership+`) m JOIN accounts a ON a.id=m.account_id
 LEFT JOIN provider_accounts pa ON pa.account_id=m.account_id
 WHERE m.provider_id=$1 AND a.type IN ('apikey','gateway')
 ORDER BY pa.observation->>'checked_at' NULLS FIRST,m.account_id LIMIT 40`, providerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []service.ProviderRefreshTarget
	for rows.Next() {
		var target service.ProviderRefreshTarget
		if err := rows.Scan(&target.AccountID, &target.ChosenGroup, &target.ChosenRate, &target.ChoiceKeyDigest); err != nil {
			return nil, err
		}
		out = append(out, target)
	}
	return out, rows.Err()
}

func (r *accountRepository) SetProviderAccountChoice(ctx context.Context, accountID int64, group string, rate *float64, keyDigest string) error {
	_, err := r.providerExecutor(ctx).ExecContext(ctx, `UPDATE provider_accounts
 SET chosen_group=$2,chosen_rate=$3,chosen_key_digest=$4,
 observation=CASE WHEN chosen_group=$2 AND chosen_rate IS NOT DISTINCT FROM $3::numeric AND chosen_key_digest=$4 THEN observation ELSE NULL END
 WHERE account_id=$1`, accountID, group, rate, keyDigest)
	return err
}

func (r *channelRepository) SaveProviderKeyRefresh(ctx context.Context, provider *service.MatureProvider, siteType string, observations map[int64]service.ProviderKeyObservation, failureReason string) (*service.MatureProvider, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var current int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM mature_providers
 WHERE id=$1 AND revision=$2 AND base_url=$3 AND auth_mode='key' FOR UPDATE`, provider.ID, provider.Revision, provider.BaseURL).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mature_providers WHERE id=$1)`, provider.ID).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, service.ErrMatureProviderNotFound
		}
		return nil, service.ErrMatureProviderConflict
	}
	if err != nil {
		return nil, err
	}
	digests, err := lockProviderObservationIdentities(ctx, tx, provider, observations)
	if err != nil {
		return nil, err
	}
	for id, observation := range observations {
		if observation.KeyDigest == "" || digests[id] != observation.KeyDigest {
			continue
		}
		raw, err := service.MarshalProviderKeyObservation(observation)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO provider_accounts(account_id,provider_id,observation)
 SELECT m.account_id,m.provider_id,$3 FROM (`+providerMembership+`) m WHERE m.account_id=$1 AND m.provider_id=$2
 ON CONFLICT (account_id) DO UPDATE SET observation=EXCLUDED.observation
 WHERE provider_accounts.provider_id=EXCLUDED.provider_id
 AND (provider_accounts.observation->>'key_digest' IS DISTINCT FROM $4
 OR (provider_accounts.observation->>'checked_at')::timestamptz <= $5)`, id, provider.ID, raw, observation.KeyDigest, observation.CheckedAt); err != nil {
			return nil, err
		}
	}
	balances, err := readProviderObservations(ctx, tx, provider.ID, provider.BaseURL)
	if err != nil {
		return nil, err
	}
	metrics, connected := service.AggregateProviderKeyObservations(balances)
	status := "disconnected"
	if connected || failureReason == "" {
		status = "connected"
	}
	raw, err := json.Marshal(metrics)
	if err != nil {
		return nil, err
	}
	out, err := scanMatureProvider(tx.QueryRowContext(ctx, `UPDATE mature_providers
 SET metrics=$2,status=$3,observed_at=NOW(),last_error=$4,site_type=$5
 WHERE id=$1 RETURNING `+matureProviderColumns, provider.ID, raw, status, failureReason, siteType))
	if err != nil {
		return nil, err
	}
	if err := updateMatureProviderAlert(ctx, tx, out); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func lockProviderObservationIdentities(ctx context.Context, tx *sql.Tx, provider *service.MatureProvider, observations map[int64]service.ProviderKeyObservation) (map[int64]string, error) {
	if len(observations) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(observations))
	for id := range observations {
		ids = append(ids, id)
	}
	// A refresh uses a copy of the account obtained before the remote calls.
	// Take account locks in the same order as bulk account updates and verify
	// the current key and effective address before writing those observations.
	rows, err := tx.QueryContext(ctx, `SELECT a.id,`+providerObservationIdentityColumns+`
 FROM (`+providerMembership+`) m JOIN accounts a ON a.id=m.account_id
 WHERE m.provider_id=$1 AND a.id=ANY($3) AND a.deleted_at IS NULL
 ORDER BY a.id FOR SHARE OF a`, provider.ID, provider.BaseURL, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	digests := make(map[int64]string, len(ids))
	for rows.Next() {
		var id int64
		var account service.Account
		var base, chat, digest, protocol string
		if err := rows.Scan(&id, &account.Platform, &account.Type, &base, &chat, &digest, &protocol); err != nil {
			return nil, err
		}
		account.Credentials = providerAddressCredentials(base, chat, protocol)
		if digest != "" && providerObservationAddressMatches(&account, provider.BaseURL) {
			digests[id] = digest
		}
	}
	return digests, rows.Err()
}

func readProviderObservations(ctx context.Context, tx sqlExecutor, providerID int64, providerBase string) ([]*service.ProviderKeyObservation, error) {
	rows, err := tx.QueryContext(ctx, `SELECT pa.observation,`+providerObservationIdentityColumns+`
 FROM (`+providerMembership+`) m JOIN accounts a ON a.id=m.account_id
 LEFT JOIN provider_accounts pa ON pa.account_id=a.id
 WHERE m.provider_id=$1 ORDER BY m.account_id`, providerID, providerBase)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*service.ProviderKeyObservation
	for rows.Next() {
		var account service.Account
		var raw []byte
		var base, chat, digest, protocol string
		if err := rows.Scan(&raw, &account.Platform, &account.Type, &base, &chat, &digest, &protocol); err != nil {
			return nil, err
		}
		account.Credentials = providerAddressCredentials(base, chat, protocol)
		out = append(out, readProviderObservation(raw, &account, providerBase, digest))
	}
	return out, rows.Err()
}

func (r *accountRepository) LockProviderLimitFollowers(ctx context.Context, providerID int64, oldLimit int) ([]int64, error) {
	rows, err := r.providerExecutor(ctx).QueryContext(ctx, `SELECT a.id FROM accounts a
 JOIN (`+providerMembership+`) m ON m.account_id=a.id
 WHERE m.provider_id=$1 AND a.deleted_at IS NULL AND a.concurrency=$2
 ORDER BY a.id FOR UPDATE OF a`, providerID, oldLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
