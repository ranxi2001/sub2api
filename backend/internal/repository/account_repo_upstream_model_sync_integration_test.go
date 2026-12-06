//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAutomaticModelSyncClaimIsSharedAndSurvivesStaleAccountEdit(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	otherInstance := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	account := mustCreateAccount(t, tx.Client(), &service.Account{
		Name: "model-sync-claim", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "key-keep"},
	})
	stale, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	claimed, err := repo.ClaimAutomaticUpstreamModelSync(ctx, account.ID, now, now.Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, claimed)
	claimed, err = otherInstance.ClaimAutomaticUpstreamModelSync(ctx, account.ID, now.Add(time.Minute), now.Add(6*time.Minute))
	require.NoError(t, err)
	require.False(t, claimed, "a different application instance must observe the same attempt window")

	stale.Name = "edited-after-attempt"
	stale.Extra = map[string]any{"note": "from-stale-form", service.UpstreamModelSyncExtraKey: map[string]any{"next_attempt_unix": 0}}
	require.NoError(t, repo.Update(ctx, stale))
	claimed, err = otherInstance.ClaimAutomaticUpstreamModelSync(ctx, account.ID, now.Add(2*time.Minute), now.Add(7*time.Minute))
	require.NoError(t, err)
	require.False(t, claimed, "ordinary edits cannot reset or forge the service-owned attempt window")
	claimed, err = otherInstance.ClaimAutomaticUpstreamModelSync(ctx, account.ID, now.Add(5*time.Minute), now.Add(10*time.Minute))
	require.NoError(t, err)
	require.True(t, claimed)
}

func TestApplyUpstreamModelsPreservesCredentialsAndInvalidatesScheduler(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	account := mustCreateAccount(t, tx.Client(), &service.Account{
		Name: "model-sync-apply", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "key-keep", "base_url": "https://provider.example/v1", "model_mapping": map[string]any{"old": "old"}},
		Extra:       map[string]any{"unrelated": "keep"},
	})
	cache := &schedulerCacheRecorder{}
	repo.schedulerCache = cache
	expected, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	applied, err := repo.UpdateUpstreamModelMappingIfUnchanged(ctx, expected, map[string]string{"live": "live"})
	require.NoError(t, err)
	require.True(t, applied)
	latest, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, "key-keep", latest.GetCredential("api_key"))
	require.Equal(t, "https://provider.example/v1", latest.GetCredential("base_url"))
	require.Equal(t, map[string]any{"live": "live"}, latest.Credentials["model_mapping"])
	require.Equal(t, "keep", latest.Extra["unrelated"])
	require.Equal(t, service.StatusActive, latest.Status)
	require.True(t, latest.Schedulable)
	require.Len(t, cache.setAccounts, 1)
	require.Equal(t, "live", cache.setAccounts[0].GetMappedModel("live"))
	var outboxCount int
	require.NoError(t, scanSingleRow(ctx, repo.sql,
		"SELECT COUNT(*) FROM scheduler_outbox WHERE account_id=$1 AND event_type=$2",
		[]any{account.ID, service.SchedulerOutboxEventAccountChanged}, &outboxCount))
	require.Equal(t, 1, outboxCount)

	latest.Credentials["api_key"] = "rotated-key"
	_, err = tx.Client().Account.UpdateOneID(account.ID).SetCredentials(latest.Credentials).Save(ctx)
	require.NoError(t, err)
	applied, err = repo.UpdateUpstreamModelMappingIfUnchanged(ctx, expected, map[string]string{"stale": "stale"})
	require.NoError(t, err)
	require.False(t, applied, "a late catalog must not overwrite a credential rotation")
	latest, err = repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, "rotated-key", latest.GetCredential("api_key"))
	require.Equal(t, map[string]any{"live": "live"}, latest.Credentials["model_mapping"])
	require.Len(t, cache.setAccounts, 1, "a skipped CAS must not publish a stale scheduler snapshot")
}

func TestGatewayUpstreamModelsPersistOnlyAccountMapping(t *testing.T) {
	for _, kind := range []string{"new_api", "sub2api"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			tx := testEntTx(t)
			repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
			account := mustCreateAccount(t, tx.Client(), &service.Account{
				Name: "gateway-model-sync", Platform: service.PlatformGateway, Type: service.AccountTypeGateway,
				Credentials: map[string]any{"upstream_kind": kind, "api_key": "synthetic-key", "base_url": "https://relay.example",
					"unrelated": map[string]any{"keep": true}, "model_mapping": map[string]any{"old": "old"}},
			})
			group, err := tx.Client().Group.Create().SetName("gateway-model-group").SetPlatform(service.PlatformOpenAI).Save(ctx)
			require.NoError(t, err)
			require.NoError(t, repo.BindGroups(ctx, account.ID, []int64{group.ID}))
			beforeGroup, err := tx.Client().Group.Get(ctx, group.ID)
			require.NoError(t, err)
			expected, err := repo.GetByID(ctx, account.ID)
			require.NoError(t, err)
			applied, err := repo.UpdateUpstreamModelMappingIfUnchanged(ctx, expected, map[string]string{"live": "live", "public": "live"})
			require.NoError(t, err)
			require.True(t, applied)
			latest, err := repo.GetByID(ctx, account.ID)
			require.NoError(t, err)
			require.Equal(t, "synthetic-key", latest.GetCredential("api_key"))
			require.Equal(t, map[string]any{"keep": true}, latest.Credentials["unrelated"])
			require.Equal(t, map[string]any{"live": "live", "public": "live"}, latest.Credentials["model_mapping"])
			require.Equal(t, []int64{group.ID}, latest.GroupIDs)
			afterGroup, err := tx.Client().Group.Get(ctx, group.ID)
			require.NoError(t, err)
			require.Equal(t, beforeGroup.ModelAllowlist, afterGroup.ModelAllowlist, "fetch/apply must never distribute models into groups")
		})
	}
}

func TestOAuthDegradationNativeModelSyncFencesAccountAvailabilityChanges(t *testing.T) {
	for _, change := range []string{"scheduling paused", "status changed"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			tx := testEntTx(t)
			repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
			account := mustCreateAccount(t, tx.Client(), &service.Account{
				Name: "degradation-native-model-sync-fence", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
				Status: service.StatusActive, Schedulable: true,
				Credentials: map[string]any{"access_token": "fixture-token", "model_mapping": map[string]any{"old": "old"}},
			})
			expected, err := repo.GetByID(ctx, account.ID)
			require.NoError(t, err)
			update := tx.Client().Account.UpdateOneID(account.ID)
			if change == "scheduling paused" {
				update.SetSchedulable(false)
			} else {
				update.SetStatus(service.StatusDisabled)
			}
			_, err = update.Save(ctx)
			require.NoError(t, err)
			cache := &schedulerCacheRecorder{}
			repo.schedulerCache = cache
			applied, err := repo.UpdateUpstreamModelMappingIfUnchanged(ctx, expected, map[string]string{"new": "new"})
			require.NoError(t, err)
			require.False(t, applied, "a catalog fetched before native pause must not overwrite the model mapping")
			latest, err := repo.GetByID(ctx, account.ID)
			require.NoError(t, err)
			require.Equal(t, expected.Credentials, latest.Credentials)
			require.Empty(t, cache.setAccounts, "the skipped catalog must not publish scheduler state")
			var outboxCount int
			require.NoError(t, scanSingleRow(ctx, repo.sql, "SELECT COUNT(*) FROM scheduler_outbox WHERE account_id=$1", []any{account.ID}, &outboxCount))
			require.Zero(t, outboxCount)
		})
	}
}

func TestModelSyncFencesDisabledConfigAndOldMetadata(t *testing.T) {
	ctx := t.Context()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	account := mustCreateAccount(t, tx.Client(), &service.Account{
		Name: "sync-fence", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "fixture"},
	})
	stale, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	config := map[string]any{service.ModelWhitelistAutoSyncExtraKey: map[string]any{"enabled": false}}
	_, err = tx.Client().Account.UpdateOneID(account.ID).SetExtra(config).Save(ctx)
	require.NoError(t, err)
	now := time.Now().UTC()
	claimed, err := repo.ClaimAutomaticUpstreamModelSync(ctx, account.ID, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.False(t, claimed)
	applied, err := repo.UpdateUpstreamModelMappingIfUnchanged(ctx, stale, map[string]string{"new": "new"})
	require.NoError(t, err)
	require.False(t, applied)
	metadata := service.UpstreamModelMetadataSnapshot{Source: "upstream", SyncedAt: now.Format(time.RFC3339Nano)}
	applied, err = repo.UpdateUpstreamModelMetadataIfUnchanged(ctx, stale, metadata)
	require.NoError(t, err)
	require.False(t, applied)
	current, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	previous := *current
	applied, err = repo.UpdateUpstreamModelMetadataIfUnchanged(ctx, current, metadata)
	require.NoError(t, err)
	require.True(t, applied)
	older := metadata
	older.SyncedAt = now.Add(-time.Minute).Format(time.RFC3339Nano)
	applied, err = repo.UpdateUpstreamModelMetadataIfUnchanged(ctx, &previous, older)
	require.NoError(t, err)
	require.False(t, applied, "older discovery cannot clobber a new metadata snapshot")
}

func TestModelCatalogBatchHydratesSharedMembership(t *testing.T) {
	ctx := t.Context()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	first := mustCreateGroup(t, tx.Client(), &service.Group{Name: "catalog-batch-first", Platform: service.PlatformOpenAI})
	second := mustCreateGroup(t, tx.Client(), &service.Group{Name: "catalog-batch-second", Platform: service.PlatformOpenAI})
	account := mustCreateAccount(t, tx.Client(), &service.Account{Name: "catalog-batch", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"model_mapping": map[string]any{"kept": "kept"}}})
	require.NoError(t, repo.BindGroups(ctx, account.ID, []int64{first.ID, second.ID}))
	catalogs, err := repo.ListSchedulableModelCatalogByGroupIDs(ctx, []int64{first.ID, second.ID})
	require.NoError(t, err)
	for _, id := range []int64{first.ID, second.ID} {
		require.Len(t, catalogs[id], 1)
		require.Equal(t, account.ID, catalogs[id][0].ID)
		require.ElementsMatch(t, []int64{first.ID, second.ID}, catalogs[id][0].GroupIDs)
	}
}
