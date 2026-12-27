//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestCodexVideoReadProbePersistence(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	now := time.Now()
	result := map[string]any{"supported": true, "checked_at": now.Unix(), "next_at": now.Add(24 * time.Hour).Unix()}
	a := &service.Account{Name: "video-auto", Platform: "openai", Type: "apikey", Status: "active", Concurrency: 1,
		Credentials: map[string]any{"api_key": "first", "base_url": "https://example.com"},
		Extra:       map[string]any{service.CodexVideoReadBridgeExtraKey: "auto", service.CodexVideoReadProbeKey: result}}
	require.NoError(t, repo.Create(ctx, a))
	due := func(at time.Time) []int64 {
		ids, err := repo.ListDueVideoReadProbes(ctx, at)
		require.NoError(t, err)
		return ids
	}
	load := func() *service.Account {
		current, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		return current
	}
	require.Contains(t, due(now), a.ID)
	require.NoError(t, repo.SaveVideoReadProbe(ctx, load(), result))
	require.NotContains(t, due(now), a.ID)
	require.Contains(t, due(now.Add(24*time.Hour)), a.ID)
	a.Name = "stale editor"
	require.NoError(t, repo.Update(ctx, a))
	require.True(t, *load().CodexVideoReadBridgeOverride())
	old := load()
	a.Credentials["api_key"] = "second"
	require.NoError(t, repo.Update(ctx, a))
	require.NoError(t, repo.SaveVideoReadProbe(ctx, old, result))
	require.False(t, *load().CodexVideoReadBridgeOverride())
	require.Contains(t, due(now), a.ID)
	require.NoError(t, repo.SaveVideoReadProbe(ctx, load(), result))
	require.NoError(t, repo.UpdateCredentials(ctx, a.ID, map[string]any{"api_key": "third", "base_url": "https://example.com"}))
	require.Contains(t, due(now), a.ID)
	require.NoError(t, repo.SaveVideoReadProbe(ctx, load(), result))
	_, err := repo.BulkUpdate(ctx, []int64{a.ID}, service.AccountBulkUpdate{Credentials: map[string]any{"base_url": "https://other.example.com"}})
	require.NoError(t, err)
	require.Contains(t, due(now), a.ID)
	old = load()
	_, err = repo.BulkUpdate(ctx, []int64{a.ID}, service.AccountBulkUpdate{Extra: map[string]any{service.CodexVideoReadBridgeExtraKey: false}})
	require.NoError(t, err)
	require.NoError(t, repo.SaveVideoReadProbe(ctx, old, result))
	require.NotContains(t, load().Extra, service.CodexVideoReadProbeKey)
	require.NotContains(t, due(now.Add(25*time.Hour)), a.ID)
}
