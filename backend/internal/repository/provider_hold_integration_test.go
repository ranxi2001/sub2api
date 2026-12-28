//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestProviderHoldLifecycleAndSchedulerOutbox(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newAccountRepositoryWithSQL(client, integrationDB, nil)
	catalog := &channelRepository{db: integrationDB}
	provider, err := catalog.CreateMatureProvider(ctx, service.MatureProviderInput{
		Name: "hold-lifecycle-provider", BaseURL: "https://hold-lifecycle.example.com", SiteType: "other", AuthMode: "key",
	})
	require.NoError(t, err)
	defer func() { _ = catalog.DeleteMatureProvider(ctx, provider.ID, provider.Revision) }()

	group := mustCreateGroup(t, client, &service.Group{Name: "hold-lifecycle-group", Platform: service.PlatformOpenAI})
	t.Cleanup(func() { _ = client.Group.DeleteOneID(group.ID).Exec(ctx) })
	newAccount := func(name string) *service.Account {
		t.Helper()
		account := &service.Account{
			Name: name, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true,
			Extra: map[string]any{service.ProviderHoldExtraKey: map[string]any{"reason": "client value"}, "other_policy": "keep"},
		}
		require.NoError(t, repo.CreateWithAccountGroups(ctx, account, []service.AccountGroup{{GroupID: group.ID, Priority: 50}}))
		require.False(t, service.HasProviderHold(account.Extra))
		t.Cleanup(func() { _ = client.Account.DeleteOneID(account.ID).Exec(ctx) })
		return account
	}
	active := newAccount("hold-lifecycle-active")
	manual := newAccount("hold-lifecycle-manual-off")
	require.NoError(t, repo.SetSchedulable(ctx, manual.ID, false))
	require.NoError(t, repo.AttachProviderAccount(ctx, provider.ID, active.ID))
	require.NoError(t, repo.AttachProviderAccount(ctx, provider.ID, manual.ID))
	stale, err := repo.GetByID(ctx, active.ID)
	require.NoError(t, err)
	outboxCount := func(id int64) int {
		t.Helper()
		var count int
		err := integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM scheduler_outbox WHERE account_id=$1 AND event_type=$2", id, service.SchedulerOutboxEventAccountChanged).Scan(&count)
		require.NoError(t, err)
		return count
	}
	initialOutbox := outboxCount(active.ID)

	groups, err := repo.SetProviderHold(ctx, provider.ID, true, false)
	require.ErrorIs(t, err, service.ErrProviderHoldEmptiesGroups)
	require.Equal(t, []service.ProviderHoldGroup{{ID: group.ID, Name: group.Name}}, groups)
	require.Equal(t, initialOutbox, outboxCount(active.ID))

	_, err = repo.SetProviderHold(ctx, provider.ID, true, true)
	require.NoError(t, err)
	savedProvider, err := catalog.GetMatureProvider(ctx, provider.ID)
	require.NoError(t, err)
	require.NotNil(t, savedProvider.Hold)
	require.Equal(t, "manual", savedProvider.Hold.Reason)
	require.Equal(t, provider.Revision, savedProvider.Revision)
	require.Equal(t, initialOutbox+1, outboxCount(active.ID))
	require.NoError(t, repo.Update(ctx, stale))
	require.NoError(t, repo.UpdateExtra(ctx, active.ID, map[string]any{service.ProviderHoldExtraKey: nil}))

	assertState := func(id int64, held, schedulable, available bool) {
		t.Helper()
		account, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		require.Equal(t, held, service.HasProviderHold(account.Extra))
		require.Equal(t, held, service.HasProviderHold(filterSchedulerExtra(account.Extra)))
		require.Equal(t, schedulable, account.Schedulable)
		require.Equal(t, available, account.IsSchedulable())
		require.Equal(t, "keep", account.Extra["other_policy"])
		runtime, err := repo.AIOpsRuntime(ctx, []int64{id})
		require.NoError(t, err)
		require.Contains(t, runtime, id)
		require.Equal(t, held, runtime[id].ProviderHeld)
		require.False(t, runtime[id].Paused)
	}
	assertState(active.ID, true, true, false)
	assertState(manual.ID, true, false, false)

	added := newAccount("hold-lifecycle-added-under-hold")
	require.NoError(t, repo.AttachProviderAccount(ctx, provider.ID, added.ID))
	assertState(added.ID, true, true, false)
	require.NoError(t, repo.DetachProviderAccount(ctx, provider.ID, added.ID))
	assertState(added.ID, false, true, true)

	legacy := &service.Account{
		Name: "hold-lifecycle-provenance-member", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Extra: map[string]any{"provider_binding": map[string]any{"provider_id": provider.ID}, "other_policy": "keep"},
	}
	require.NoError(t, repo.Create(ctx, legacy))
	t.Cleanup(func() { _ = client.Account.DeleteOneID(legacy.ID).Exec(ctx) })
	assertState(legacy.ID, true, true, false)

	_, err = repo.SetProviderHold(ctx, provider.ID, false, false)
	require.NoError(t, err)
	assertState(active.ID, false, true, true)
	assertState(manual.ID, false, false, false)
	assertState(legacy.ID, false, true, true)

	_, err = repo.SetProviderHold(ctx, provider.ID, true, false)
	require.NoError(t, err, "the detached account is an available backup")
	require.NoError(t, catalog.DeleteMatureProvider(ctx, provider.ID, provider.Revision))
	assertState(active.ID, false, true, true)
	assertState(manual.ID, false, false, false)
	assertState(legacy.ID, false, true, true)
}

func TestProviderHoldRequiresAvailablePrivacyBackup(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newAccountRepositoryWithSQL(client, integrationDB, nil)
	catalog := &channelRepository{db: integrationDB}
	provider, err := catalog.CreateMatureProvider(ctx, service.MatureProviderInput{
		Name: "hold-privacy-provider", BaseURL: "https://hold-privacy.example.com", SiteType: "other", AuthMode: "key",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = catalog.DeleteMatureProvider(ctx, provider.ID, provider.Revision) })

	group := mustCreateGroup(t, client, &service.Group{Name: "hold-privacy-group", Platform: service.PlatformOpenAI})
	t.Cleanup(func() { _ = client.Group.DeleteOneID(group.ID).Exec(ctx) })
	require.NoError(t, client.Group.UpdateOneID(group.ID).SetRequirePrivacySet(true).Exec(ctx))

	newAccount := func(name string, extra map[string]any) int64 {
		t.Helper()
		account := &service.Account{
			Name: name, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Status: service.StatusActive, Schedulable: true, Extra: extra,
		}
		require.NoError(t, repo.CreateWithAccountGroups(ctx, account, []service.AccountGroup{{GroupID: group.ID, Priority: 50}}))
		t.Cleanup(func() { _ = client.Account.DeleteOneID(account.ID).Exec(ctx) })
		return account.ID
	}
	privacySet := map[string]any{"privacy_mode": service.PrivacyModeTrainingOff}
	memberID := newAccount("hold-privacy-member", privacySet)
	newAccount("hold-privacy-backup-unset", nil)
	require.NoError(t, repo.AttachProviderAccount(ctx, provider.ID, memberID))

	affected, err := repo.SetProviderHold(ctx, provider.ID, true, false)
	require.ErrorIs(t, err, service.ErrProviderHoldEmptiesGroups)
	require.Equal(t, []service.ProviderHoldGroup{{ID: group.ID, Name: group.Name}}, affected)

	newAccount("hold-privacy-backup-set", privacySet)
	affected, err = repo.SetProviderHold(ctx, provider.ID, true, false)
	require.NoError(t, err)
	require.Empty(t, affected)
}

func TestProviderHoldIncludesConcurrentAttachment(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client := testEntClient(t)
	repo := newAccountRepositoryWithSQL(client, integrationDB, nil)
	catalog := &channelRepository{db: integrationDB}
	provider, err := catalog.CreateMatureProvider(ctx, service.MatureProviderInput{
		Name: "hold-concurrent-attach-provider", BaseURL: "https://hold-concurrent-attach.example.com", SiteType: "other", AuthMode: "key",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = catalog.DeleteMatureProvider(context.Background(), provider.ID, provider.Revision) })
	member := &service.Account{
		Name: "hold-concurrent-attach-member", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
	}
	require.NoError(t, repo.Create(ctx, member))
	t.Cleanup(func() { _ = client.Account.DeleteOneID(member.ID).Exec(context.Background()) })

	attachTx, err := client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = attachTx.Rollback() }()
	require.NoError(t, repo.AttachProviderAccount(dbent.NewTxContext(ctx, attachTx), provider.ID, member.ID))
	var pid int
	require.NoError(t, scanSingleRow(ctx, attachTx.Client(), "SELECT pg_backend_pid()", nil, &pid))

	holdDone := make(chan error, 1)
	go func() {
		_, err := repo.SetProviderHold(ctx, provider.ID, true, false)
		holdDone <- err
	}()
	// The serializable hold must already be waiting on the uncommitted attach.
	require.Eventually(t, func() bool {
		var blocked bool
		err := integrationDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked)
		return err == nil && blocked
	}, 5*time.Second, 10*time.Millisecond, "the hold did not wait for the attaching transaction")
	require.NoError(t, attachTx.Commit())
	require.NoError(t, <-holdDone)

	savedProvider, err := catalog.GetMatureProvider(ctx, provider.ID)
	require.NoError(t, err)
	require.NotNil(t, savedProvider.Hold)
	require.Equal(t, provider.Revision, savedProvider.Revision)
	account, err := repo.GetByID(ctx, member.ID)
	require.NoError(t, err)
	require.True(t, service.HasProviderHold(account.Extra))
	require.True(t, account.Schedulable)
	require.False(t, account.IsSchedulable())
}
