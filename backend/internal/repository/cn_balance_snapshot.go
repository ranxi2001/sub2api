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

// Obtain ordering time before the persistence call, from the shared database
// clock rather than replica clocks. No lock is held during a provider request.
func (r *accountRepository) CNBalanceObservationTime(ctx context.Context) (time.Time, error) {
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, `SELECT clock_timestamp()`)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = rows.Close() }()
	var observed time.Time
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return observed, err
		}
		return observed, sql.ErrNoRows
	}
	err = rows.Scan(&observed)
	return observed.UTC(), err
}

// Admit the entire CN patch together: rejected observations must not roll back
// either threshold state or the legacy UI amount. Other extra keys are merged.
func (r *accountRepository) UpdateCNBalanceSnapshot(ctx context.Context, a *service.Account, observed time.Time, updates map[string]any) (bool, error) {
	if a == nil || observed.IsZero() || (a.Platform != service.PlatformDeepseek && a.Platform != service.PlatformKimi) {
		return false, service.ErrAccountNilInput
	}
	if dbent.TxFromContext(ctx) != nil {
		return r.updateCNBalanceSnapshotInTx(ctx, a, observed, updates)
	}
	tx, err := r.client.Tx(ctx)
	if errors.Is(err, dbent.ErrTxStarted) {
		return r.updateCNBalanceSnapshotInTx(ctx, a, observed, updates)
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	applied, err := r.updateCNBalanceSnapshotInTx(dbent.NewTxContext(ctx, tx), a, observed, updates)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if applied {
		r.syncSchedulerAccountSnapshot(ctx, a.ID)
	}
	return applied, nil
}

func (r *accountRepository) updateCNBalanceSnapshotInTx(ctx context.Context, a *service.Account, observed time.Time, updates map[string]any) (bool, error) {
	credentials, err := json.Marshal(a.Credentials)
	if err != nil {
		return false, err
	}
	var proxyID any
	if a.ProxyID != nil {
		proxyID = *a.ProxyID
	}
	client := clientFromContext(ctx, r.client)
	rows, err := client.QueryContext(ctx, `SELECT extra FROM accounts WHERE id=$1 AND platform=$2 AND type=$3 AND credentials=$4::jsonb AND proxy_id IS NOT DISTINCT FROM $5 AND deleted_at IS NULL FOR UPDATE`, a.ID, a.Platform, a.Type, string(credentials), proxyID)
	if err != nil {
		return false, err
	}
	var extra []byte
	if !rows.Next() {
		err = rows.Err()
		_ = rows.Close()
		return false, err
	}
	err = rows.Scan(&extra)
	_ = rows.Close()
	if err != nil {
		return false, err
	}
	key := a.Platform + "_balance_observation"
	var saved map[string]json.RawMessage
	if len(extra) > 0 {
		if err := json.Unmarshal(extra, &saved); err != nil {
			return false, err
		}
	}
	var previous struct {
		ObservedAt time.Time `json:"observed_at"`
	}
	if raw := saved[key]; len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &previous); err != nil {
			return false, err
		}
		if !observed.After(previous.ObservedAt) {
			return false, nil
		}
	}
	payload, err := json.Marshal(updates)
	if err != nil {
		return false, err
	}
	_, err = client.ExecContext(ctx, `UPDATE accounts SET extra=COALESCE(extra,'{}'::jsonb)||$1::jsonb,updated_at=NOW() WHERE id=$2`, string(payload), a.ID)
	return err == nil, err
}
