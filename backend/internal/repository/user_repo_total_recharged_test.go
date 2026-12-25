package repository

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAddTotalRecharged_AccumulatesAtomically(t *testing.T) {
	repo, mock := newRedeemAdjustmentRepoMock(t)
	mock.ExpectExec(`UPDATE users SET total_recharged = COALESCE\(total_recharged, 0\) \+ \$1, updated_at = NOW\(\) WHERE id = \$2 AND deleted_at IS NULL`).
		WithArgs(500.0, int64(42)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	require.NoError(t, repo.AddTotalRecharged(context.Background(), 42, 500))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAddTotalRecharged_NonPositiveSkipsDB(t *testing.T) {
	repo, mock := newRedeemAdjustmentRepoMock(t)

	require.NoError(t, repo.AddTotalRecharged(context.Background(), 42, 0))
	require.NoError(t, repo.AddTotalRecharged(context.Background(), 42, -5))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAddTotalRecharged_UserNotFound(t *testing.T) {
	repo, mock := newRedeemAdjustmentRepoMock(t)
	mock.ExpectExec(`UPDATE users SET total_recharged`).
		WithArgs(500.0, int64(404)).
		WillReturnResult(sqlmock.NewResult(0, 0))

	err := repo.AddTotalRecharged(context.Background(), 404, 500)
	require.ErrorIs(t, err, service.ErrUserNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}
