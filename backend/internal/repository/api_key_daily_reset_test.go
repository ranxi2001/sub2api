package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyUpdateDailyResetIsolation(t *testing.T) {
	repo, client := newAPIKeyRepoSQLite(t)
	ctx := context.Background()
	user := mustCreateAPIKeyRepoUser(t, ctx, client, "daily-reset@test.invalid")
	key := &service.APIKey{UserID: user.ID, Key: "sk-daily-reset-fixture", Name: "daily", Status: service.StatusActive, QuotaUsed: 17, RateLimit1d: 20}
	require.NoError(t, repo.Create(ctx, key))
	stale, err := repo.GetByID(ctx, key.ID)
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	key.Usage5h, key.Usage1d, key.Usage7d = 2, 4, 8
	key.Window5hStart, key.Window1dStart, key.Window7dStart = &now, &now, &now
	key.RateLimit1d = 25
	for _, daily := range []bool{true, false} {
		require.NoError(t, repo.Update(ctx, key, service.APIKeyUpdateFields{RateLimitUsage: true, DailyQuotaUsage: true, RateLimit1d: true}))
		// 旧快照的所有用量为零，且每日阈值过时。只应覆盖显式指定的列。
		stale.RateLimit5h = 10
		require.NoError(t, repo.Update(ctx, stale, service.APIKeyUpdateFields{RateLimit5h: true, DailyQuotaUsage: daily, RateLimitUsage: !daily}))
		got, err := repo.GetByID(ctx, key.ID)
		require.NoError(t, err)
		require.Equal(t, 17.0, got.QuotaUsed)
		require.Equal(t, 25.0, got.RateLimit1d)
		require.Equal(t, 10.0, got.RateLimit5h)
		if daily {
			require.Zero(t, got.Usage1d)
			require.Nil(t, got.Window1dStart)
			require.Equal(t, 2.0, got.Usage5h)
			require.Equal(t, 8.0, got.Usage7d)
			require.Equal(t, &now, got.Window5hStart)
			require.Equal(t, &now, got.Window7dStart)
		} else {
			require.Equal(t, 4.0, got.Usage1d)
			require.Equal(t, &now, got.Window1dStart)
			require.Zero(t, got.Usage5h)
			require.Zero(t, got.Usage7d)
			require.Nil(t, got.Window5hStart)
			require.Nil(t, got.Window7dStart)
		}
	}
}
