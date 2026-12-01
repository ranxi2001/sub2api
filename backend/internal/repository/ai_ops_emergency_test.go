//go:build unit

package repository

import (
	"context"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestAIOpsEmergencyHaltBlocksOpening(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &accountRepository{sql: db}
	m.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	m.ExpectQuery("SELECT revision,config FROM ai_ops_policy").WillReturnRows(sqlmock.NewRows([]string{"revision", "config"}).AddRow(2, `{"halted":true}`))
	event := service.AIOpsCapacityIncident{}
	require.NoError(t, repo.activateEmergency(context.Background(), tx, service.AIOpsFallbackPolicy{}, &event, time.Now()))
	require.Equal(t, "global_halt", event.Reason)
	require.Zero(t, event.AccountID)
	m.ExpectRollback()
	require.NoError(t, tx.Rollback())
	require.NoError(t, m.ExpectationsWereMet())
}
func TestAIOpsEmergencyPolicyDoesNotOverwriteNewRevision(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &accountRepository{sql: db}
	aiOpsExpectTx(m)
	m.ExpectQuery("SELECT group_id,model,revision").WithArgs(int64(1)).WillReturnRows(sqlmock.NewRows([]string{"group_id", "model", "revision"}).AddRow(2, "gpt-test", 8))
	m.ExpectRollback()
	p := service.AIOpsFallbackPolicy{ID: 1, Revision: 7, GroupID: 2, Model: "gpt-test", Mode: "disabled", MinErrors: 3, ConfirmationSeconds: 30, CooldownSeconds: 300, DailyLimit: 10}
	_, err = repo.SaveAIOpsFallbackPolicy(context.Background(), p, 1)
	require.ErrorIs(t, err, service.ErrAIOpsConflict)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestAIOpsEmergencyObservationCanBeSavedAfterBackupChanges(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &accountRepository{sql: db}
	aiOpsExpectTx(m)
	m.ExpectQuery("SELECT group_id,model,revision").WithArgs(int64(1)).WillReturnRows(sqlmock.NewRows([]string{"group_id", "model", "revision"}).AddRow(2, "fixture-model", 7))
	m.ExpectExec("UPDATE ai_ops_fallback_policies").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("UPDATE ai_ops_capacity_incidents").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectCommit()
	p := service.AIOpsFallbackPolicy{ID: 1, Revision: 7, GroupID: 2, Model: "fixture-model", Mode: "observe", Backups: []service.AIOpsBackup{{AccountID: 3, Revision: 1}}, MinErrors: 3, ConfirmationSeconds: 30, CooldownSeconds: 300, DailyLimit: 10}
	saved, err := repo.SaveAIOpsFallbackPolicy(context.Background(), p, 1)
	require.NoError(t, err)
	require.EqualValues(t, 8, saved.Revision)
	require.NoError(t, m.ExpectationsWereMet())
}
