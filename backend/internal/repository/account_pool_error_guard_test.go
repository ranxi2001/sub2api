package repository

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/poolguard"
	"github.com/stretchr/testify/require"
)

func TestPoolGuardPauseRejectsStaleConfigurationOrRecovery(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	g := &accountPoolErrorGuard{db: db, cache: map[int64]poolGuardAccount{}}
	a := poolGuardAccount{policy: poolguard.Policy{Enabled: true, Threshold: 90, WindowMinutes: 5, MinSamples: 20}, raw: `{"enabled":true}`, state: `{"generation":"old"}`}
	mock.ExpectBegin()
	// An account disabled, reconfigured, or recovered since the attempt began
	// cannot be closed by that attempt. No outbox or audit is emitted.
	mock.ExpectExec(regexp.QuoteMeta("UPDATE accounts SET status='error'")).WithArgs(int64(7), sqlmock.AnyArg(), sqlmock.AnyArg(), a.raw, a.state).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	require.NoError(t, g.pause(context.Background(), 7, a, poolguard.Evidence{Ready: true, Total: 20, Failures: 18}))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestPoolGuardAuditFailureRollsBackState(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	g := &accountPoolErrorGuard{db: db, cache: map[int64]poolGuardAccount{}}
	a := poolGuardAccount{policy: poolguard.Policy{Enabled: true, Threshold: 90, WindowMinutes: 5, MinSamples: 20}, raw: `{"enabled":true}`, state: `{}`}
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE accounts SET status='error'").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO scheduler_outbox").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO account_auto_config_events").WillReturnError(context.DeadlineExceeded)
	mock.ExpectRollback()
	require.Error(t, g.pause(context.Background(), 7, a, poolguard.Evidence{Ready: true, Total: 20, Failures: 18}))
	require.NoError(t, mock.ExpectationsWereMet())
}
