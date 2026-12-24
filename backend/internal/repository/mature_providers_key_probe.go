package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// RefreshKeyProbeProviderBalance re-derives a key_probe provider's balance
// from the billing-probe snapshots of its linked channel's member accounts
// and stores the result as the provider's current observation. It performs no
// network I/O: the snapshots were collected by the accounts' own probes.
// Revision follows the session rule (0 skips the check, otherwise it must
// match) so the manual refresh endpoint and the background claim share it.
func (r *channelRepository) RefreshKeyProbeProviderBalance(parent context.Context, id, revision int64) (*service.MatureProvider, error) {
	if id < 1 {
		return nil, service.ErrMatureProviderValidation
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	p, err := scanMatureProvider(tx.QueryRowContext(ctx, `SELECT `+matureProviderColumns+` FROM mature_providers WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return nil, err
	}
	if revision > 0 && p.Revision != revision {
		return nil, service.ErrMatureProviderConflict
	}
	if p.AuthMode != service.MatureProviderAuthModeKeyProbe {
		return nil, service.ErrMatureProviderValidation
	}
	samples, linked, err := keyProbeMemberSamples(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	balance, observedAt, currency := service.DeriveKeyProbeBalance(samples, time.Now())
	metrics := p.Metrics
	metrics.Balance = balance
	if currency != "" {
		metrics.Currency = currency
	}
	status, lastError := "unknown", service.KeyProbeBalanceNoSnapshot
	if !linked {
		lastError = service.KeyProbeBalanceNoChannel
	} else if balance != nil {
		status, lastError = "connected", ""
	}
	raw, err := json.Marshal(metrics)
	if err != nil {
		return nil, err
	}
	p, err = scanMatureProvider(tx.QueryRowContext(ctx, `UPDATE mature_providers SET metrics=$2::jsonb,status=$3,last_error=$4,observed_at=$5,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1 RETURNING `+matureProviderColumns,
		id, string(raw), status, lastError, observedAt))
	if err != nil {
		return nil, err
	}
	if err = updateMatureProviderAlert(ctx, tx, p); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return p, nil
}

// keyProbeMemberSamples reads the stored balance snapshots of every live
// account bound to the provider's linked channel. The second result reports
// whether a channel link exists at all, which the caller turns into a
// distinct "not obtained" reason.
func keyProbeMemberSamples(ctx context.Context, tx *sql.Tx, providerID int64) ([]service.KeyProbeBalanceSample, bool, error) {
	var channelID int64
	err := tx.QueryRowContext(ctx, `SELECT channel_id FROM provider_profit_links WHERE provider_id=$1`, providerID).Scan(&channelID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.extra->'upstream_billing_probe'->'balance'
 FROM upstream_channel_bindings b JOIN accounts a ON a.id=b.account_id
 WHERE b.channel_id=$1 AND a.deleted_at IS NULL AND a.extra->'upstream_billing_probe'->'balance' IS NOT NULL`, channelID)
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = rows.Close() }()
	samples := []service.KeyProbeBalanceSample{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, true, err
		}
		var snap service.UpstreamBalanceSnapshot
		if err = json.Unmarshal(raw, &snap); err != nil {
			// A malformed stored snapshot is unusable evidence, not a reason
			// to fail the whole derivation.
			continue
		}
		if sample, ok := service.KeyProbeSampleFromSnapshot(&snap); ok {
			samples = append(samples, sample)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, true, err
	}
	return samples, true, rows.Close()
}

var _ service.KeyProbeBalanceRepository = (*channelRepository)(nil)
