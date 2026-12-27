//go:build unit

package service

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/stretchr/testify/require"
)

func supplierMockClient(t *testing.T) (*ent.Client, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, mock.ExpectationsWereMet())
		_ = db.Close()
	})
	return ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db))), mock
}

func TestSupplierInviteRegistration(t *testing.T) {
	for _, token := range []string{"", "wrong", "current"} {
		t.Run("token_"+token, func(t *testing.T) {
			repo := &userRepoStub{nextID: 12}
			auth := newAuthService(repo, map[string]string{SettingKeyRegistrationEnabled: "true", SettingKeySupplierInviteToken: "current"}, nil, nil)
			if token == "current" {
				client, mock := supplierMockClient(t)
				auth.entClient = client
				mock.ExpectBegin()
				mock.ExpectQuery("SELECT supplier_id FROM users.*FOR UPDATE").WithArgs(12).WillReturnRows(sqlmock.NewRows([]string{"supplier_id"}).AddRow(nil))
				mock.ExpectQuery("WITH profile AS .*INSERT INTO suppliers.*UPDATE users SET supplier_id").WithArgs(12, "invite").WillReturnRows(sqlmock.NewRows([]string{"supplier_id"}).AddRow(42))
				mock.ExpectCommit()
			}
			_, user, err := auth.RegisterWithSupplierInvite(context.Background(), "vendor@example.com", "password", "", "", "", "", token)
			require.NoError(t, err)
			require.Equal(t, 1, repo.guardedCreates)
			if token == "current" {
				require.Equal(t, int64(42), *user.SupplierID)
			} else {
				require.Nil(t, user.SupplierID)
			}
		})
	}
}

func TestSupplierGrantRevokeAndRestore(t *testing.T) {
	client, mock := supplierMockClient(t)
	admin := &adminServiceImpl{entClient: client, userRepo: &userRepoStub{user: &User{ID: 12, Role: RoleUser}}}
	for index, enabled := range []bool{true, false, true} {
		mock.ExpectBegin()
		rows := sqlmock.NewRows([]string{"supplier_id"})
		if index == 0 {
			rows.AddRow(nil)
		} else {
			rows.AddRow(42)
		}
		mock.ExpectQuery("SELECT supplier_id FROM users.*FOR UPDATE").WithArgs(12).WillReturnRows(rows)
		switch index {
		case 0:
			mock.ExpectQuery("INSERT INTO suppliers.*UPDATE users SET supplier_id").WithArgs(12, "grant").WillReturnRows(sqlmock.NewRows([]string{"supplier_id"}).AddRow(42))
		case 1:
			mock.ExpectExec("UPDATE suppliers SET status='disabled'").WithArgs(42).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec("UPDATE accounts SET supplier_paused=true,schedulable=false.*WHERE supplier_id=.*INSERT INTO scheduler_outbox").WithArgs(42).WillReturnResult(sqlmock.NewResult(0, 3))
		case 2:
			mock.ExpectExec("UPDATE suppliers SET status='active'").WithArgs(42).WillReturnResult(sqlmock.NewResult(0, 1))
		}
		mock.ExpectCommit()
		user, err := admin.UpdateUser(context.Background(), 12, &UpdateUserInput{Supplier: &enabled})
		require.NoError(t, err)
		require.Equal(t, int64(42), *user.SupplierID)
	}
}

func TestSupplierBindingTargets(t *testing.T) {
	settings := SupplierBindingSettings{
		Rules: []SupplierBindRule{
			{Platform: "openai", GroupIDs: []int64{3, 2}},
			{Platform: "openai", ModelPattern: "gpt-", GroupIDs: []int64{1, 2}},
			{Platform: "openai", ModelPattern: "upstream", GroupIDs: []int64{4}},
			{Platform: "gemini", GroupIDs: []int64{5}},
		},
		Overrides: map[int64][]int64{8: {7, 7}, 9: {}},
	}
	models := map[string]json.RawMessage{"gpt-test": json.RawMessage(`"upstream"`)}
	require.Equal(t, []int64{1, 2, 3}, settings.targets(1, "openai", models))
	require.Equal(t, []int64{2, 3}, settings.targets(1, "openai", nil))
	require.Equal(t, []int64{7}, settings.targets(8, "openai", models))
	require.Empty(t, settings.targets(9, "openai", models))
}

type supplierResultMatcher struct{}

func (supplierResultMatcher) Match(value driver.Value) bool {
	var result supplierBindingResult
	text, ok := value.(string)
	return ok && json.Unmarshal([]byte(text), &result) == nil && !result.At.IsZero() &&
		len(result.BoundGroupIDs) == 1 && result.BoundGroupIDs[0] == 8 && len(result.Skipped) == 1 &&
		result.Skipped[0] == (SupplierBindingSkip{GroupID: 7, Reason: "supplier_binding_forbidden"})
}

func TestSupplierDefaultRateApprovesAndBindsPastForbiddenGroup(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ctx := WithSupplierActor(context.Background(), 19)
	settings := SupplierBindingSettings{Rules: []SupplierBindRule{{Platform: "openai", GroupIDs: []int64{7, 8}}}}
	mock.ExpectBegin()
	mock.ExpectExec("SELECT set_config").WithArgs("19").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE accounts SET rate_multiplier=.*supplier_review_status='approved'.*NOT supplier_rate_override.*supplier_review_status='pending'").WithArgs(42, 0.0, 19, true).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT a.id FROM accounts.*NOT EXISTS .*account_groups").WithArgs(42).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(12))
	mock.ExpectQuery("SELECT supplier_id,platform.*supplier_review_status='approved'.*NOT supplier_paused").WithArgs(12).WillReturnRows(sqlmock.NewRows([]string{"sid", "platform", "models"}).AddRow(42, "openai", `{}`))
	for _, groupID := range []int64{7, 8} {
		mock.ExpectExec("SAVEPOINT supplier_bind").WillReturnResult(sqlmock.NewResult(0, 0))
		insert := mock.ExpectQuery("INSERT INTO account_groups.*ON CONFLICT DO NOTHING").WithArgs(12, groupID)
		if groupID == 7 {
			insert.WillReturnError(errors.New("pq: supplier policy forbids group binding"))
			mock.ExpectExec("ROLLBACK TO SAVEPOINT supplier_bind").WillReturnResult(sqlmock.NewResult(0, 0))
		} else {
			insert.WillReturnRows(sqlmock.NewRows([]string{"live"}).AddRow(true))
		}
		mock.ExpectExec("RELEASE SAVEPOINT supplier_bind").WillReturnResult(sqlmock.NewResult(0, 0))
	}
	mock.ExpectExec("UPDATE accounts SET extra=jsonb_set").WithArgs(12, supplierResultMatcher{}).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	rate := 0.0
	require.NoError(t, settings.ApplySupplierDefaultRate(ctx, tx, 42, &rate, true))
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}
