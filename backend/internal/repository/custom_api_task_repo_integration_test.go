//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCustomAPITaskRepository(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	owner := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: owner.ID, Key: "sk-fixture-" + uuid.NewString(), Name: "video"})
	repo := NewCustomAPITaskRepository(db, client)
	create := func(id string, checkAt time.Time) *service.CustomAPITask {
		task := &service.CustomAPITask{API: "seedance", TaskID: id, UserID: owner.ID, APIKeyID: key.ID, AccountID: 7, Model: "m", UpstreamModel: "um", CreatedAt: time.Now(),
			Data: service.CustomAPITaskData{Parts: map[string]string{"kind": "a"}, Meter: service.CustomAPIMeter{Kind: "units", Units: 5},
				Request: &service.PricingRequest{Params: map[string][]string{"resolution": {"1080p"}}}}}
		require.NoError(t, repo.Create(ctx, task, checkAt))
		require.Positive(t, task.ID)
		return task
	}
	past := time.Now().Add(-time.Minute)
	task := create("t-1", past)
	create("t-later", time.Now().Add(time.Hour))
	repeated := *task
	require.ErrorIs(t, repo.Create(ctx, &repeated, past), service.ErrCustomAPITaskExists)

	found, err := repo.Find(ctx, "seedance", "t-1", key.ID)
	require.NoError(t, err)
	require.Equal(t, service.CustomTaskRunning, found.State)
	require.Equal(t, task.Data, found.Data)
	for _, other := range []struct {
		api, id string
		key     int64
	}{{"other", "t-1", key.ID}, {"seedance", "t-2", key.ID}, {"seedance", "t-1", key.ID + 1}} {
		found, err = repo.Find(ctx, other.api, other.id, other.key)
		require.NoError(t, err)
		require.Nil(t, found)
	}

	due, err := repo.Due(ctx, time.Minute, 10)
	require.NoError(t, err)
	require.Len(t, due, 1)
	require.Equal(t, 1, due[0].Checks)
	due, err = repo.Due(ctx, time.Minute, 10)
	require.NoError(t, err)
	require.Empty(t, due, "another node cannot take a task that is being checked")

	data := task.Data
	data.Result, data.Meter.Units = "https://v/1.mp4", 9
	changed, err := repo.Finish(ctx, task.ID, service.CustomTaskSucceeded, "", data, past)
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = repo.Finish(ctx, task.ID, service.CustomTaskFailed, "", data, past)
	require.NoError(t, err)
	require.False(t, changed, "a task ends once")
	due, err = repo.Due(ctx, time.Minute, 10)
	require.NoError(t, err)
	require.Len(t, due, 1, "a succeeded task waits for its charge")
	require.Equal(t, 9.0, due[0].Data.Meter.Units)
	require.NotNil(t, due[0].FinishedAt)
	require.NoError(t, repo.Postpone(ctx, task.ID, past, "again"))
	left, err := repo.Unfinished(ctx, []string{"other"})
	require.NoError(t, err)
	require.Equal(t, "seedance", left)
	left, err = repo.Unfinished(ctx, []string{"seedance"})
	require.NoError(t, err)
	require.Empty(t, left)
	require.NoError(t, repo.Close(ctx, task.ID, service.CustomTaskSettled))
	due, err = repo.Due(ctx, time.Minute, 10)
	require.NoError(t, err)
	require.Empty(t, due)

	recent, err := repo.Recent(ctx, "seedance", 10)
	require.NoError(t, err)
	require.Len(t, recent, 2)
	require.Equal(t, owner.Email, recent[0].User)
	recent, err = repo.Recent(ctx, "other", 10)
	require.NoError(t, err)
	require.Empty(t, recent)

	loaded, deleted, err := repo.Key(ctx, key.ID)
	require.NoError(t, err)
	require.False(t, deleted)
	require.Equal(t, owner.ID, loaded.User.ID)
	require.NoError(t, client.APIKey.DeleteOneID(key.ID).Exec(ctx))
	loaded, deleted, err = repo.Key(ctx, key.ID)
	require.NoError(t, err)
	require.True(t, deleted, "deleting the key does not avoid the charge")
	require.Equal(t, owner.ID, loaded.User.ID)
	_, _, err = repo.Key(ctx, key.ID+1000)
	require.ErrorIs(t, err, service.ErrAPIKeyNotFound)
}

func TestCustomAPIAccountList(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	create := func(name, platform string, credentials map[string]any) *service.Account {
		return mustCreateAccount(t, client, &service.Account{Name: name, Platform: platform, Type: service.AccountTypeAPIKey, Credentials: credentials})
	}
	only := create("only", service.PlatformOpenAI, map[string]any{"base_url": "https://a", "openai_capabilities": []any{"custom:video"}})
	both := create("both", service.PlatformOpenAI, map[string]any{"openai_capabilities": map[string]any{"chat_completions": true, "custom:video": true, "custom:other": false}})
	create("plain", service.PlatformOpenAI, map[string]any{"base_url": "https://custom:video"})
	create("grok", service.PlatformGrok, map[string]any{"openai_capabilities": []any{"custom:video"}})
	accounts, err := NewCustomAPITaskRepository(db, client).Accounts(ctx)
	require.NoError(t, err)
	require.Equal(t, []service.CustomAPIAccount{
		{ID: only.ID, Name: "only", Status: only.Status, BaseURL: "https://a", APIs: []string{"video"}, Only: true},
		{ID: both.ID, Name: "both", Status: both.Status, APIs: []string{"video"}},
	}, accounts)
}
