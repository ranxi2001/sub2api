package repository

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
)

func TestSetUpstreamBalanceErrorCommitsOnlyAppliedObservation(t *testing.T) {
	writeErr := errors.New("atomic account/outbox write failed")
	commitErr := errors.New("commit failed")
	for _, tc := range []struct {
		name         string
		affected     int64
		writeErr     error
		commitErr    error
		wantErr      error
		wantApplied  bool
		proxyChanged bool
	}{
		{name: "fresh observation", affected: 1, wantApplied: true},
		{name: "account identity or state changed"},
		{name: "same proxy ID with changed configuration", proxyChanged: true},
		{name: "atomic write failed", writeErr: writeErr, wantErr: writeErr},
		{name: "commit failed", affected: 1, commitErr: commitErr, wantErr: commitErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
			t.Cleanup(func() { _ = client.Close() })
			repo := newAccountRepositoryWithSQL(client, db, nil)
			proxyID := int64(9)
			a := &service.Account{
				ID: 17, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "fixture-key"}, ProxyID: &proxyID,
				Proxy: &service.Proxy{ID: proxyID, Protocol: "http", Host: "old.example", Port: 8080,
					Username: "user", Password: "pass", Status: service.StatusActive},
			}
			host := a.Proxy.Host
			if tc.proxyChanged {
				host = "new.example"
			}
			mock.ExpectBegin()
			mock.ExpectQuery(`(?s)` + regexp.QuoteMeta("SELECT protocol, host, port") + `.*` + regexp.QuoteMeta("FOR SHARE")).
				WithArgs(proxyID).
				WillReturnRows(sqlmock.NewRows([]string{"protocol", "host", "port", "username", "password", "status"}).
					AddRow("http", host, 8080, "user", "pass", service.StatusActive))
			if !tc.proxyChanged {
				write := mock.ExpectExec(`(?s)`+regexp.QuoteMeta("WITH changed AS")+`.*`+
					regexp.QuoteMeta("WHERE id = $1 AND deleted_at IS NULL AND type = 'apikey' AND platform = $3")+`.*`+
					regexp.QuoteMeta("AND credentials = $4::jsonb AND proxy_id IS NOT DISTINCT FROM $5 AND schedulable = TRUE")+`.*`+
					regexp.QuoteMeta("AND (status = 'active' OR (status = 'error' AND error_message = $2))")+`.*`+
					regexp.QuoteMeta("INSERT INTO scheduler_outbox (event_type, account_id)")+`.*`+
					regexp.QuoteMeta("SELECT $6, id FROM changed")).
					WithArgs(a.ID, service.UpstreamBalanceExhaustedError, a.Platform, `{"api_key":"fixture-key"}`, proxyID, service.SchedulerOutboxEventAccountChanged)
				if tc.writeErr != nil {
					write.WillReturnError(tc.writeErr)
				} else {
					write.WillReturnResult(sqlmock.NewResult(0, tc.affected))
				}
			}
			if tc.affected > 0 && tc.writeErr == nil {
				commit := mock.ExpectCommit()
				if tc.commitErr != nil {
					commit.WillReturnError(tc.commitErr)
				}
			} else {
				mock.ExpectRollback()
			}

			applied, err := repo.SetUpstreamBalanceError(context.Background(), a)

			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.wantApplied, applied)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
