package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

const authorizeAllGroupsSQL = `INSERT INTO subsite_groups \(subsite_id, group_id, enabled\) ` +
	`SELECT s.id, g.id, TRUE FROM subsites s CROSS JOIN groups g ` +
	`WHERE s.id = \$1 AND s.status <> 'closed' AND g.deleted_at IS NULL AND g.is_exclusive IS NOT TRUE ` +
	`ORDER BY g.id ON CONFLICT \(subsite_id, group_id\) DO NOTHING$`

func TestSubsiteAuthorizeAllNonExclusiveGroups(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectExec(authorizeAllGroupsSQL).WithArgs(7).WillReturnResult(sqlmock.NewResult(0, 2))

	added, err := NewSubsiteRepository(db).AuthorizeGroups(t.Context(), 7, true, nil)
	require.NoError(t, err)
	require.EqualValues(t, 2, added)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSyncSubsiteGroupAuthorization(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := &groupRepository{sql: db}
	mock.ExpectExec(`INSERT INTO subsite_groups (subsite_id, group_id, enabled)
		SELECT s.id, $1, TRUE FROM subsites s WHERE s.status <> 'closed'
		ON CONFLICT (subsite_id, group_id) DO NOTHING`).WithArgs(3).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(`DELETE FROM subsite_groups WHERE group_id=$1`).WithArgs(3).WillReturnResult(sqlmock.NewResult(0, 2))

	repo.syncSubsiteGroupAuthorization(t.Context(), 3, false)
	repo.syncSubsiteGroupAuthorization(t.Context(), 3, true)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSubsiteCreateKeepsSiteOnAuthorizationFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectQuery("INSERT INTO subsites").WithArgs(5, "site").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec(authorizeAllGroupsSQL).WithArgs(7).WillReturnError(errors.New("authorization failed"))
	mock.ExpectQuery("SELECT .* FROM subsites s WHERE s.id=").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{
		"id", "owner_user_id", "status", "site_name", "site_subtitle", "logo_url", "contact_url", "footer_text", "created_at",
		"admin_password_set", "opening_fee_amount", "opening_fee_status", "rebate_mode", "markup_rate",
	}).AddRow(7, 5, "active", "site", "", "", "", "", time.Now(), false, 0, "none", "", 0))

	site, err := NewSubsiteRepository(db).Create(t.Context(), 5, "site")
	require.NoError(t, err)
	require.EqualValues(t, 7, site.ID)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSubsiteOpeningRollsBackOnAuthorizationFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	authErr := errors.New("authorization failed")
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT balance FROM users").WithArgs(5).WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(10))
	mock.ExpectQuery("INSERT INTO subsites").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec(authorizeAllGroupsSQL).WithArgs(7).WillReturnError(authErr)
	mock.ExpectRollback()

	site, err := NewSubsiteRepository(db).CreateOpening(t.Context(), 5, service.SubsiteOpeningParams{SiteName: "site"})
	require.ErrorIs(t, err, authErr)
	require.Nil(t, site)
	require.NoError(t, mock.ExpectationsWereMet())
}
