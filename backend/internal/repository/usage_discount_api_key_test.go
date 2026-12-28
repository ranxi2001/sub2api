//go:build unit

package repository

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestActiveUsageDiscountIsScopedToUserAndGroup(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	end := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT rate, ends_at FROM usage_discount_grants WHERE user_id=$1 AND group_id=$2 AND starts_at<=now() AND ends_at>now() ORDER BY starts_at DESC LIMIT 1")).
		WithArgs(int64(42), int64(9)).
		WillReturnRows(sqlmock.NewRows([]string{"rate", "ends_at"}).AddRow(.9091, end))

	repo := &apiKeyRepository{sql: db}
	grant, err := repo.ActiveUsageDiscount(context.Background(), 42, 9)
	require.NoError(t, err)
	require.NotNil(t, grant)
	require.InDelta(t, .9091, grant.Rate, 1e-9)
	require.Equal(t, end, grant.EndsAt)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestActiveUsageDiscountOmitsExpiredGrant(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("SELECT rate, ends_at FROM usage_discount_grants").WithArgs(int64(42), int64(9)).WillReturnRows(sqlmock.NewRows([]string{"rate", "ends_at"}))
	grant, err := (&apiKeyRepository{sql: db}).ActiveUsageDiscount(context.Background(), 42, 9)
	require.NoError(t, err)
	require.Nil(t, grant)
	require.NoError(t, mock.ExpectationsWereMet())
}
