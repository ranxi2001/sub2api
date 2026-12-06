//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGetByKeyForAuthCarriesGroupForceOpenAIFast(t *testing.T) {
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	group := mustCreateGroup(t, integrationEntClient, &service.Group{
		Name: fmt.Sprintf("fast-proj-group-%d", suffix), Platform: service.PlatformOpenAI,
		RateMultiplier: 1, ForceOpenAIFast: true, FreeOpenAIFast: true, FreeOpenAIUltrafast: true,
	})
	user := mustCreateUser(t, integrationEntClient, &service.User{
		Email: fmt.Sprintf("fast-proj-%d@example.com", suffix), Concurrency: 5,
	})
	groupID := group.ID
	keyValue := fmt.Sprintf("sk-fast-proj-%d", suffix)
	apiKeyRepo := NewAPIKeyRepository(integrationEntClient, integrationDB)
	key := &service.APIKey{UserID: user.ID, GroupID: &groupID, Key: keyValue, Name: "fast-proj", Status: service.StatusActive}
	require.NoError(t, apiKeyRepo.Create(ctx, key))
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM auth_cache_invalidation_outbox WHERE cache_key = encode(sha256(convert_to($1, 'UTF8')), 'hex')", keyValue)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id = $1", key.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id = $1", user.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id = $1", group.ID)
		require.NoError(t, err)
	})

	got, err := apiKeyRepo.GetByKeyForAuth(ctx, keyValue)
	require.NoError(t, err)
	require.NotNil(t, got.Group)
	require.True(t, got.Group.ForceOpenAIFast)
	require.True(t, got.Group.FreeOpenAIFast)
	require.True(t, got.Group.FreeOpenAIUltrafast)
}

func TestFreeUltrafastGroupPersistence(t *testing.T) {
	ctx := context.Background()
	repo := NewGroupRepository(integrationEntClient, integrationDB)
	group := &service.Group{Name: fmt.Sprintf("ultra-persist-%d", time.Now().UnixNano()), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, MaxReasoningEffortOverLimit: "downgrade", RateMultiplier: .6, FreeOpenAIUltrafast: true}
	require.NoError(t, repo.Create(ctx, group))
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", group.ID)
		require.NoError(t, err)
	})
	saved, err := repo.GetByID(ctx, group.ID)
	require.NoError(t, err)
	require.True(t, saved.FreeOpenAIUltrafast)
	require.False(t, saved.FreeOpenAIFast)
	saved.FreeOpenAIUltrafast = false
	saved.FreeOpenAIFast = true
	require.NoError(t, repo.Update(ctx, saved))
	reloaded, err := repo.GetByID(ctx, group.ID)
	require.NoError(t, err)
	require.False(t, reloaded.FreeOpenAIUltrafast)
	require.True(t, reloaded.FreeOpenAIFast)
}

func TestGetByKeyForAuthCarriesGroupForceOpenAIUltrafast(t *testing.T) {
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	group := mustCreateGroup(t, integrationEntClient, &service.Group{
		Name: fmt.Sprintf("ultrafast-proj-group-%d", suffix), Platform: service.PlatformOpenAI,
		RateMultiplier: 1, ForceOpenAIUltrafast: true, ForceOpenAIFastOAuthOnly: true, ForceOpenAIUltrafastOAuthOnly: true,
	})
	user := mustCreateUser(t, integrationEntClient, &service.User{
		Email: fmt.Sprintf("ultrafast-proj-%d@example.com", suffix), Concurrency: 5,
	})
	groupID := group.ID
	keyValue := fmt.Sprintf("sk-ultrafast-proj-%d", suffix)
	apiKeyRepo := NewAPIKeyRepository(integrationEntClient, integrationDB)
	key := &service.APIKey{UserID: user.ID, GroupID: &groupID, Key: keyValue, Name: "ultrafast-proj", Status: service.StatusActive}
	require.NoError(t, apiKeyRepo.Create(ctx, key))
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM auth_cache_invalidation_outbox WHERE cache_key = encode(sha256(convert_to($1, 'UTF8')), 'hex')", keyValue)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id = $1", key.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id = $1", user.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id = $1", group.ID)
		require.NoError(t, err)
	})

	got, err := apiKeyRepo.GetByKeyForAuth(ctx, keyValue)
	require.NoError(t, err)
	require.NotNil(t, got.Group)
	require.True(t, got.Group.ForceOpenAIUltrafast)
	require.True(t, got.Group.ForceOpenAIUltrafastOAuthOnly)
	require.True(t, got.Group.ForceOpenAIFastOAuthOnly)
	require.False(t, got.Group.ForceOpenAIFast)
}

func TestGroupUltrafastOAuthOnlyPersistence(t *testing.T) {
	ctx := context.Background()
	repo := NewGroupRepository(integrationEntClient, integrationDB)
	group := &service.Group{Name: fmt.Sprintf("ultra-oauth-%d", time.Now().UnixNano()), Platform: service.PlatformOpenAI,
		Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, MaxReasoningEffortOverLimit: "downgrade",
		RateMultiplier: 1, ForceOpenAIUltrafast: true, ForceOpenAIFastOAuthOnly: true, ForceOpenAIUltrafastOAuthOnly: true}
	require.NoError(t, repo.Create(ctx, group))
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", group.ID)
		require.NoError(t, err)
	})
	saved, err := repo.GetByID(ctx, group.ID)
	require.NoError(t, err)
	require.True(t, saved.ForceOpenAIUltrafastOAuthOnly)
	require.True(t, saved.ForceOpenAIFastOAuthOnly)
	saved.ForceOpenAIUltrafastOAuthOnly = false
	saved.ForceOpenAIFastOAuthOnly = false
	require.NoError(t, repo.Update(ctx, saved))
	reloaded, err := repo.GetByID(ctx, group.ID)
	require.NoError(t, err)
	require.False(t, reloaded.ForceOpenAIUltrafastOAuthOnly)
	require.False(t, reloaded.ForceOpenAIFastOAuthOnly)
	require.True(t, reloaded.ForceOpenAIUltrafast)
}
