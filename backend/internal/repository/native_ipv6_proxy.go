package repository

import (
	"context"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/nativeipv6"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// A concurrent binder can win after the service precheck. Preserve the same
// conflict response for INSERT, single updates and bulk statements.
func nativeIPv6BindingError(err error) error {
	var pgErr *pq.Error
	if errors.As(err, &pgErr) && pgErr.Constraint == "native_ipv6_account_owner" {
		return service.ErrNativeIPv6Assigned.WithCause(err)
	}
	return err
}

// Allocation holds this lock while the new address is brought up, so instances
// sharing the database cannot pick the same address.
const nativeIPv6AllocationLock = 742319830445

func (r *proxyRepository) ListNativeIPv6Addresses(ctx context.Context) ([]service.NativeIPv6Address, error) {
	return listNativeIPv6Addresses(ctx, r.client)
}

// Raw SQL on purpose: soft-deleted entries must stay visible here.
func listNativeIPv6Addresses(ctx context.Context, client *dbent.Client) (items []service.NativeIPv6Address, err error) {
	rows, err := client.QueryContext(ctx, `SELECT host, deleted_at IS NOT NULL FROM proxies WHERE protocol='ipv6' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	for rows.Next() {
		var item service.NativeIPv6Address
		if err = rows.Scan(&item.Host, &item.Deleted); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *proxyRepository) CreateNativeIPv6Proxy(ctx context.Context, choose func(context.Context, []service.NativeIPv6Address) (string, error)) (*service.Proxy, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	if _, err = client.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(nativeIPv6AllocationLock)); err != nil {
		return nil, err
	}
	issued, err := listNativeIPv6Addresses(ctx, client)
	if err != nil {
		return nil, err
	}
	host, err := choose(ctx, issued)
	if err != nil {
		return nil, err
	}
	created, err := client.Proxy.Create().
		SetName("IPv6 " + host).
		SetProtocol(nativeipv6.Scheme).
		SetHost(host).
		SetPort(0).
		SetStatus(service.StatusActive).
		SetFallbackMode(service.FallbackModeNone).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return proxyEntityToService(created), nil
}
