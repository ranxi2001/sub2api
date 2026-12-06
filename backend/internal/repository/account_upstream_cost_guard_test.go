package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUpstreamCostGuardFencedOutbox(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := &accountRepository{sql: db}
	now := time.Now().UTC()
	v := service.UpstreamCostGuardVerdict{Held: true, Status: "blocked"}
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	m.ExpectExec("WITH changed AS").WithArgs(int64(7), string(raw), now, false, service.SchedulerOutboxEventAccountChanged).WillReturnResult(sqlmock.NewResult(0, 0))
	changed, err := repo.ApplyUpstreamCostGuard(context.Background(), 7, v, now)
	require.NoError(t, err)
	require.False(t, changed, "stale worker cannot mutate or publish")
	changed, err = repo.ApplyUpstreamCostGuard(context.Background(), 7, v, time.Time{})
	require.NoError(t, err)
	require.False(t, changed)
	require.NoError(t, m.ExpectationsWereMet())
}
func TestUpstreamCostGuardManagedProjection(t *testing.T) {
	extra := map[string]any{service.UpstreamCostGuardExtraKey: map[string]any{"enabled": true}, service.UpstreamCostGuardStateExtraKey: map[string]any{"held": true}, "unrelated": true}
	stripped := stripCodexFingerprintSeedFromExtraUpdate(extra)
	require.NotContains(t, stripped, service.UpstreamCostGuardExtraKey)
	require.NotContains(t, stripped, service.UpstreamCostGuardStateExtraKey)
	require.Equal(t, true, stripped["unrelated"])
	a := &service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Extra: filterSchedulerExtra(extra)}
	require.False(t, a.IsSchedulable(), "hold must survive scheduler cache serialization")
	delete(a.Extra, service.UpstreamCostGuardStateExtraKey)
	require.True(t, a.IsSchedulable())
}
