//go:build unit || integration

package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type quotaAuthSpy struct {
	service.APIKeyAuthCacheInvalidator
	invalidate func(string)
}

func (s quotaAuthSpy) InvalidateAuthCacheByKey(_ context.Context, key string) { s.invalidate(key) }

func TestQuotaDeltaInvalidationRequiresCommit(t *testing.T) {
	for _, fail := range []bool{false, true} {
		db, m, err := sqlmock.New()
		require.NoError(t, err)
		defer db.Close()
		m.ExpectBegin()
		m.ExpectQuery("SELECT pg_try_advisory_xact_lock").WithArgs(int64(0x53554232514c444c)).WillReturnRows(sqlmock.NewRows([]string{"locked"}).AddRow(true))
		m.ExpectExec("SET LOCAL lock_timeout='100ms'").WillReturnResult(sqlmock.NewResult(0, 0))
		m.ExpectQuery("SELECT id,api_key_id,.*quota_epoch FROM api_key_quota_delta_ledger").WithArgs(256).WillReturnRows(sqlmock.NewRows([]string{"id", "api_key_id", "mergeable", "quota_epoch"}).AddRow(1, 7, true, 0).AddRow(2, 7, true, 0).AddRow(3, 7, false, 0))
		m.ExpectExec("SELECT id FROM api_keys").WithArgs("{7}").WillReturnResult(sqlmock.NewResult(0, 1))
		for _, ids := range []string{"{1,2}", "{3}"} {
			m.ExpectQuery("WITH pending AS MATERIALIZED").WithArgs(ids, service.StatusAPIKeyActive, service.StatusAPIKeyQuotaExhausted).WillReturnRows(sqlmock.NewRows([]string{"id", "key"}).AddRow(7, "test-key"))
		}
		commit := m.ExpectCommit()
		failure := errors.New("commit failed")
		if fail {
			commit.WillReturnError(failure)
		}
		var keys []string
		spy := quotaAuthSpy{invalidate: func(key string) { require.NoError(t, m.ExpectationsWereMet()); keys = append(keys, key) }}
		n, err := (&usageBillingRepository{db: db}).FlushAPIKeyQuotaDeltas(context.Background(), spy)
		if fail {
			require.ErrorIs(t, err, failure)
			require.Zero(t, n)
			require.Empty(t, keys)
		} else {
			require.NoError(t, err)
			require.Equal(t, 3, n)
			require.Equal(t, []string{"test-key"}, keys)
		}
		require.NoError(t, m.ExpectationsWereMet())
	}
}
