package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const matureProviderColumns = `max_concurrency,refresh_interval_seconds,auth_mode,account,user_id,(credential_cipher<>''),last_error,id,revision,name,site_type,base_url,notes,cost_multiplier,low_balance_threshold,suppress_low_balance_alert,status,metrics,observed_at,updated_at,hold`

func scanMatureProvider(row interface{ Scan(...any) error }, extra ...any) (*service.MatureProvider, error) {
	var p service.MatureProvider
	var raw, hold []byte
	args := []any{&p.MaxConcurrency, &p.RefreshIntervalSeconds, &p.AuthMode, &p.Account, &p.UserID, &p.HasCredential, &p.LastError, &p.ID, &p.Revision, &p.Name, &p.SiteType, &p.BaseURL, &p.Notes, &p.CostMultiplier, &p.LowBalanceThreshold, &p.SuppressLowBalanceAlert, &p.Status, &raw, &p.ObservedAt, &p.UpdatedAt, &hold}
	err := row.Scan(append(args, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrMatureProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &p.Metrics); err != nil {
		return nil, err
	}
	if len(hold) != 0 {
		if err = json.Unmarshal(hold, &p.Hold); err != nil {
			return nil, err
		}
	}
	return &p, nil
}

func (r *channelRepository) ListMatureProviders(parent context.Context, search, status string, page, size int) (service.MatureProviderPage, error) {
	out := service.MatureProviderPage{Items: []service.MatureProvider{}, Page: page, PageSize: size}
	if page < 1 || page > 1000000 || size < 1 || size > 100 || len(search) > 120 {
		return out, service.ErrMatureProviderValidation
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	// Count and page share one snapshot even while another instance writes.
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	where := ` WHERE ($1='' OR strpos(lower(name),lower($1))>0) AND ($2='' OR status=$2)`
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM mature_providers`+where, search, status).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+matureProviderColumns+` FROM mature_providers`+where+` ORDER BY id DESC LIMIT $3 OFFSET $4`, search, status, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		p, e := scanMatureProvider(rows)
		if e != nil {
			return out, e
		}
		out.Items = append(out.Items, *p)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (r *channelRepository) GetMatureProvider(parent context.Context, id int64) (*service.MatureProvider, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	query := `SELECT ` + matureProviderColumns + ` FROM mature_providers WHERE id=$1`
	if tx := dbent.TxFromContext(ctx); tx != nil {
		return queryMatureProvider(ctx, tx.Client(), query, id)
	}
	return scanMatureProvider(r.db.QueryRowContext(ctx, query, id))
}

func (r *channelRepository) CreateMatureProvider(parent context.Context, in service.MatureProviderInput) (*service.MatureProvider, error) {
	if err := service.ValidateMatureProviderInput(&in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	if in.AuthMode == service.MatureProviderAuthModeKey {
		if in.SiteType == "" {
			in.SiteType = "other"
		}
		if in.RefreshIntervalSeconds == nil {
			interval := 300
			in.RefreshIntervalSeconds = &interval
		}
	}
	return scanMatureProvider(r.db.QueryRowContext(ctx, `INSERT INTO mature_providers(name,site_type,base_url,notes,cost_multiplier,low_balance_threshold,suppress_low_balance_alert,auth_mode,account,user_id,credential_cipher,refresh_interval_seconds,max_concurrency) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,COALESCE($11,''),COALESCE($12,0),NULLIF($13::int,0)) RETURNING `+matureProviderColumns, in.Name, in.SiteType, in.BaseURL, in.Notes, in.CostMultiplier, in.LowBalanceThreshold, in.SuppressLowBalanceAlert, in.AuthMode, in.Account, in.UserID, in.CredentialCipher, in.RefreshIntervalSeconds, in.MaxConcurrency))
}

func (r *channelRepository) UpdateMatureProvider(parent context.Context, id int64, in service.MatureProviderInput) (*service.MatureProvider, error) {
	if err := service.ValidateMatureProviderInput(&in); err != nil {
		return nil, err
	}
	if id < 1 || in.Revision == nil || *in.Revision < 1 {
		return nil, service.ErrMatureProviderValidation
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	if tx := dbent.TxFromContext(ctx); tx != nil {
		return r.updateMatureProvider(ctx, tx.Client(), id, in)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	p, err := r.updateMatureProvider(ctx, tx, id, in)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return p, nil
}

func (r *channelRepository) updateMatureProvider(ctx context.Context, tx sqlExecutor, id int64, in service.MatureProviderInput) (*service.MatureProvider, error) {
	// A single conditional update is the cross-instance compare-and-swap. An
	// identity change invalidates observations; it never carries old metrics.
	p, err := queryMatureProvider(ctx, tx, `UPDATE mature_providers SET
 status=CASE WHEN base_url<>$5 OR site_type<>COALESCE(NULLIF($4,''),site_type) OR auth_mode<>$10 OR account<>$11 OR user_id<>$12 OR $13::text IS NOT NULL THEN 'unknown' ELSE status END,
 metrics=CASE WHEN base_url<>$5 OR site_type<>COALESCE(NULLIF($4,''),site_type) OR auth_mode<>$10 OR account<>$11 OR user_id<>$12 OR $13::text IS NOT NULL THEN '{"balance":null,"today_spend":null,"total_spend":null,"total_recharge":null,"currency":""}'::jsonb ELSE metrics END,
 observed_at=CASE WHEN base_url<>$5 OR site_type<>COALESCE(NULLIF($4,''),site_type) OR auth_mode<>$10 OR account<>$11 OR user_id<>$12 OR $13::text IS NOT NULL THEN NULL ELSE observed_at END,
 credential_cipher=COALESCE($13,CASE WHEN base_url<>$5 OR site_type<>COALESCE(NULLIF($4,''),site_type) OR auth_mode<>$10 OR account<>$11 OR user_id<>$12 OR $13::text IS NOT NULL THEN '' ELSE credential_cipher END),
 last_error=CASE WHEN base_url<>$5 OR site_type<>COALESCE(NULLIF($4,''),site_type) OR auth_mode<>$10 OR account<>$11 OR user_id<>$12 OR $13::text IS NOT NULL THEN '' ELSE last_error END,
 next_refresh_at=CASE WHEN $10='key' AND (auth_mode<>'key' OR base_url<>$5) THEN NOW() ELSE next_refresh_at END,
 refresh_interval_seconds=COALESCE($14,CASE WHEN auth_mode<>'key' AND $10='key' THEN 300 ELSE refresh_interval_seconds END),auth_mode=$10,account=$11,user_id=$12,name=$3,site_type=COALESCE(NULLIF($4,''),site_type),base_url=$5,notes=$6,cost_multiplier=$7,low_balance_threshold=$8,suppress_low_balance_alert=$9,max_concurrency=NULLIF(COALESCE($15,max_concurrency),0),revision=revision+1,updated_at=NOW()
 WHERE id=$1 AND revision=$2 RETURNING `+matureProviderColumns, id, *in.Revision, in.Name, in.SiteType, in.BaseURL, in.Notes, in.CostMultiplier, in.LowBalanceThreshold, in.SuppressLowBalanceAlert, in.AuthMode, in.Account, in.UserID, in.CredentialCipher, in.RefreshIntervalSeconds, in.MaxConcurrency)
	if errors.Is(err, service.ErrMatureProviderNotFound) {
		var exists bool
		if err = scanSingleRow(ctx, tx, `SELECT EXISTS(SELECT 1 FROM mature_providers WHERE id=$1)`, []any{id}, &exists); err != nil {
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
	// Identity/credential changes invalidate observations and their episode.
	// Resolve old alerts in the same transaction as the configuration update.
	if p.Status == "unknown" || p.LowBalanceThreshold == nil || p.SuppressLowBalanceAlert {
		if _, err = tx.ExecContext(ctx, `UPDATE mature_provider_alerts SET resolved_at=clock_timestamp() WHERE provider_id=$1 AND resolved_at IS NULL`, id); err != nil {
			return nil, err
		}
	} else if err = updateMatureProviderAlert(ctx, tx, p); err != nil {
		return nil, err
	}
	return p, nil
}

func queryMatureProvider(ctx context.Context, q sqlQueryer, query string, args ...any) (*service.MatureProvider, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrMatureProviderNotFound
	}
	return scanMatureProvider(rows)
}

func (r *channelRepository) DeleteMatureProvider(parent context.Context, id, revision int64) error {
	if id < 1 || revision < 1 {
		return service.ErrMatureProviderValidation
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var currentRevision int64
	err = tx.QueryRowContext(ctx, `SELECT revision FROM mature_providers WHERE id=$1 FOR UPDATE`, id).Scan(&currentRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrMatureProviderNotFound
	}
	if err != nil {
		return err
	}
	if currentRevision != revision {
		return service.ErrMatureProviderConflict
	}
	ids, err := providerHoldMemberIDs(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err = writeProviderAccountHold(ctx, tx, ids, nil); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM mature_providers WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}
