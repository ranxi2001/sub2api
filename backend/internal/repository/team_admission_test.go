//go:build unit

package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestTeamAdmissionTransactionReplay(t *testing.T) {
	for _, tc := range []struct {
		code  pq.ErrorCode
		retry bool
	}{{"55P03", true}, {"40P01", true}, {"57014", false}, {"40001", false}, {"23505", false}, {"", false}} {
		t.Run(string(tc.code), func(t *testing.T) {
			db, m, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			insert := func() *sqlmock.ExpectedExec {
				m.ExpectBegin()
				m.ExpectExec("SET LOCAL lock_timeout = '1500ms'").WillReturnResult(sqlmock.NewResult(0, 0))
				m.ExpectQuery("SELECT t.balance.*FOR UPDATE OF t,m").WithArgs(1, 2, 3).WillReturnRows(sqlmock.NewRows([]string{"balance", "used", "limit", "daily", "dayLimit", "monthly", "monthLimit"}).AddRow(1, 0, 0, 0, 0, 0, 0))
				return m.ExpectExec("INSERT INTO team_request_leases").WithArgs("lease", 1, 2, 3)
			}
			var failure error = errors.New("connection interrupted")
			if tc.code != "" {
				failure = fmt.Errorf("insert: %w", &pq.Error{Code: tc.code})
			}
			insert().WillReturnError(failure)
			m.ExpectRollback()
			if tc.retry {
				insert().WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
			}
			r := &teamRepository{db: db}
			err = r.BeginRequest(t.Context(), 1, 2, 3, "lease")
			if tc.retry {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, failure)
			}
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}

func TestTeamAdmissionDeadlineStopsBackoff(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	m.ExpectBegin()
	m.ExpectExec("SET LOCAL lock_timeout").WillReturnError(&pq.Error{Code: "55P03"})
	m.ExpectRollback()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	r := &teamRepository{db: db}
	require.ErrorIs(t, r.BeginRequest(ctx, 1, 2, 3, "lease"), context.DeadlineExceeded)
	require.NoError(t, m.ExpectationsWereMet())
}
