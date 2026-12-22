//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPelicanSelfAdmissionAndPrivacy(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	user := mustCreateUser(t, client, &service.User{})
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	t.Cleanup(func() {
		_, _ = integrationDB.Exec("DELETE FROM pelican_self_tests WHERE user_id=$1", user.ID)
		_, _ = integrationDB.Exec("DELETE FROM groups WHERE id=$1", group.ID)
		_, _ = integrationDB.Exec("DELETE FROM users WHERE id=$1", user.ID)
	})
	repo := NewPelicanSelfTestRepository(integrationDB)
	cfg := service.PelicanSelfSettings{Enabled: true, GroupIDs: []int64{group.ID}, Since: time.Now().AddDate(0, 0, -5)}
	batch := service.PelicanSelfBatch{UserID: user.ID, KeyID: 5, Name: "otter", Question: &service.PelicanTestConfig{
		ActualPrompt: "immutable snapshot", ReasoningEffort: "high", ModelID: "m"},
		PelicanSelfInput: service.PelicanSelfInput{BatchID: uuid.NewString(), GroupID: group.ID, ModelID: "m", Count: 2}}

	var wg sync.WaitGroup
	var results [2][]service.PelicanSelfSample
	var fresh [2]bool
	var errs [2]error
	for i := range results {
		wg.Go(func() { results[i], fresh[i], errs[i] = repo.Reserve(ctx, batch) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	require.NotEqual(t, fresh[0], fresh[1])
	require.Equal(t, results[0], results[1])
	require.Len(t, results[0], 2)
	first, second := results[0][0], results[0][1]
	require.NotEqual(t, first.RequestID, second.RequestID)
	batch.BatchID = uuid.NewString()
	batch.Count = 8
	more, created, err := repo.Reserve(ctx, batch)
	require.NoError(t, err)
	require.True(t, created)
	require.Len(t, more, 8)
	require.NoError(t, repo.Finish(ctx, first.ID, "<svg/>", "", 120))
	require.NoError(t, repo.Finish(ctx, second.ID, "must not be saved", "no_artwork", 210))
	list := func(q service.PelicanSelfQuery) []service.PelicanSelfWork {
		q.Limit = 48
		rows, e := repo.List(ctx, cfg, q)
		require.NoError(t, e)
		return rows
	}
	public := list(service.PelicanSelfQuery{Group: group.Name, Model: "m", Question: "ott"})
	require.Len(t, public, 1)
	require.Empty(t, public[0].ResponseText)
	require.Empty(t, list(service.PelicanSelfQuery{ID: second.ID}))
	require.Empty(t, list(service.PelicanSelfQuery{ID: first.ID, UserID: user.ID + 1}))
	detail := list(service.PelicanSelfQuery{ID: first.ID})
	require.Len(t, detail, 1)
	require.Equal(t, "<svg/>", detail[0].ResponseText)
	body, err := json.Marshal(detail)
	require.NoError(t, err)
	for _, field := range []string{"user_id", "api_key", "request_id", "private", "error", "cost", "immutable snapshot"} {
		require.NotContains(t, string(body), field)
	}
	owned := list(service.PelicanSelfQuery{UserID: user.ID, ID: second.ID})
	require.Len(t, owned, 1)
	require.Empty(t, owned[0].ResponseText)
	require.Equal(t, "no_artwork", owned[0].Private.Error)
	require.Nil(t, owned[0].Private.Cost)
	admin := list(service.PelicanSelfQuery{ID: first.ID, Admin: true})
	require.Equal(t, user.ID, admin[0].Private.UserID)
	require.Equal(t, first.RequestID, admin[0].Private.RequestID)
	source, _, err := repo.Source(ctx, cfg, "user", first.ID, user.ID)
	require.NoError(t, err)
	require.Equal(t, batch.Question.ActualPrompt, source.ActualPrompt)
	require.NoError(t, repo.Remove(ctx, first.ID))
	for _, id := range []int64{first.ID, second.ID, more[0].ID} {
		require.ErrorIs(t, repo.SetVisibility(ctx, cfg, user.ID, id, true), service.ErrPelicanShowcaseItemNotFound)
	}
	require.Empty(t, list(service.PelicanSelfQuery{}))
	_, _, err = repo.Source(ctx, cfg, "user", first.ID, user.ID)
	require.ErrorIs(t, err, service.ErrPelicanSelfSource)
	require.True(t, list(service.PelicanSelfQuery{UserID: user.ID, ID: first.ID})[0].Private.Removed)
	mine := service.PelicanSelfQuery{UserID: user.ID, Grouped: true, GroupID: group.ID}
	history := list(mine)
	require.Len(t, history, 10)
	require.Equal(t, 10, history[0].GroupCount)
	require.Equal(t, "running", history[2].Private.Status)
	mine.UserID++
	require.Empty(t, list(mine))

	// Three batches in one group must exceed the station's 20-item cap without eviction.
	for range 2 {
		batch.BatchID = uuid.NewString()
		next, created, err := repo.Reserve(ctx, batch)
		require.NoError(t, err)
		require.True(t, created)
		more = append(more, next...)
	}
	for _, sample := range more {
		require.NoError(t, repo.Finish(ctx, sample.ID, "<svg/>", "", 120))
	}
	all := service.PelicanSelfQuery{Group: group.Name}
	require.Len(t, list(all), 24)
	secondGroup := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	t.Cleanup(func() { _, _ = integrationDB.Exec("DELETE FROM groups WHERE id=$1", secondGroup.ID) })
	cfg.GroupIDs = append(cfg.GroupIDs, secondGroup.ID)
	batch.BatchID, batch.GroupID, batch.Count = uuid.NewString(), secondGroup.ID, 1
	other, _, err := repo.Reserve(ctx, batch)
	require.NoError(t, err)
	require.NoError(t, repo.Finish(ctx, other[0].ID, "<html></html>", "", 55))
	grouped := service.PelicanSelfQuery{Grouped: true, Limit: 4, Model: "m", Question: "ott"}
	items, err := repo.List(ctx, cfg, grouped)
	require.NoError(t, err)
	require.Len(t, items, 5)
	require.Equal(t, 24, items[0].GroupCount)
	require.Equal(t, service.PlatformOpenAI, items[0].Platform)
	require.Nil(t, items[0].Private)
	require.Empty(t, items[0].ResponseText)
	require.Equal(t, other[0].ID, items[4].ID)
	require.Equal(t, 1, items[4].GroupCount)
	grouped.GroupID, grouped.Offset = group.ID, 4
	nextPage, err := repo.List(ctx, cfg, grouped)
	require.NoError(t, err)
	require.Len(t, nextPage, 4)
	require.NotEqual(t, items[0].ID, nextPage[0].ID)
	expired := more[0].ID
	_, err = integrationDB.Exec("UPDATE pelican_self_tests SET created_at = '1999-01-01' WHERE id=$1", expired)
	require.NoError(t, err)
	require.Len(t, list(all), 23)
	_, _, err = repo.Source(ctx, cfg, "user", expired, user.ID)
	require.ErrorIs(t, err, service.ErrPelicanSelfSource)
	cfg.Since = time.Time{}
	require.Len(t, list(all), 24)
	require.NoError(t, repo.Cleanup(ctx, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)))
	require.Len(t, list(all), 23)
	require.Empty(t, list(service.PelicanSelfQuery{UserID: user.ID, ID: expired}))
}

func TestPelicanPrivateQuestionAndWorkVisibility(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	u := mustCreateUser(t, client, &service.User{})
	g := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	t.Cleanup(func() {
		_, _ = integrationDB.Exec("DELETE FROM users WHERE id=$1", u.ID)
		_, _ = integrationDB.Exec("DELETE FROM groups WHERE id=$1", g.ID)
	})
	r := NewPelicanSelfTestRepository(integrationDB)
	bank, err := r.PersonalBank(ctx, u.ID)
	require.NoError(t, err)
	require.Empty(t, bank.Questions)
	bank.Questions = []string{"private otter", "private pelican"}
	require.NoError(t, r.SavePersonalBank(ctx, u.ID, bank))
	require.EqualValues(t, 1, bank.Revision)
	stale := *bank
	bank.Questions = bank.Questions[1:]
	require.NoError(t, r.SavePersonalBank(ctx, u.ID, bank))
	require.ErrorIs(t, r.SavePersonalBank(ctx, u.ID, &stale), service.ErrPelicanBankConflict)
	saved, err := r.PersonalBank(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, bank, saved)
	other, err := r.PersonalBank(ctx, u.ID+1)
	require.NoError(t, err)
	require.Empty(t, other.Questions)
	cfg := service.PelicanSelfSettings{Enabled: true, GroupIDs: []int64{g.ID}}
	b := service.PelicanSelfBatch{UserID: u.ID, KeyID: 1, Personal: true, Name: "private pelican",
		Question:         &service.PelicanTestConfig{ActualPrompt: "original", ReasoningEffort: "high"},
		PelicanSelfInput: service.PelicanSelfInput{BatchID: uuid.NewString(), GroupID: g.ID, ModelID: "m", Count: 1}}
	rows, _, err := r.Reserve(ctx, b)
	require.NoError(t, err)
	id := rows[0].ID
	require.NoError(t, r.Finish(ctx, id, "<svg/>", "", 60))
	bank.Questions = []string{}
	require.NoError(t, r.SavePersonalBank(ctx, u.ID, bank))
	for _, uid := range []int64{0, u.ID + 1} {
		works, err := r.List(ctx, cfg, service.PelicanSelfQuery{ID: id, UserID: uid, Limit: 1})
		require.NoError(t, err)
		require.Empty(t, works)
	}
	own, err := r.List(ctx, cfg, service.PelicanSelfQuery{ID: id, UserID: u.ID, Limit: 1})
	require.NoError(t, err)
	require.Len(t, own, 1)
	require.True(t, own[0].Private.Personal)
	require.Equal(t, "<svg/>", own[0].ResponseText)
	admin, err := r.List(ctx, cfg, service.PelicanSelfQuery{ID: id, Admin: true, Limit: 1})
	require.NoError(t, err)
	require.Len(t, admin, 1)
	require.Empty(t, admin[0].Question)
	require.Empty(t, admin[0].ResponseText)
	admin, err = r.List(ctx, cfg, service.PelicanSelfQuery{ID: id, Admin: true, Question: "pelican", Limit: 1})
	require.NoError(t, err)
	require.Empty(t, admin)
	_, _, err = r.Source(ctx, cfg, "user", id, u.ID)
	require.ErrorIs(t, err, service.ErrPelicanSelfSource)
	_, _, err = r.Source(ctx, cfg, "mine", id, u.ID+1)
	require.ErrorIs(t, err, service.ErrPelicanSelfSource)
	source, _, err := r.Source(ctx, cfg, "mine", id, u.ID)
	require.NoError(t, err)
	require.Equal(t, "original", source.ActualPrompt)
	require.ErrorIs(t, r.SetVisibility(ctx, cfg, u.ID+1, id, true), service.ErrPelicanShowcaseItemNotFound)
	require.ErrorIs(t, r.SetVisibility(ctx, service.PelicanSelfSettings{}, u.ID, id, true), service.ErrPelicanShowcaseItemNotFound)
	require.NoError(t, r.SetVisibility(ctx, cfg, u.ID, id, true))
	shared, err := r.List(ctx, cfg, service.PelicanSelfQuery{ID: id, Limit: 1})
	require.NoError(t, err)
	require.Len(t, shared, 1)
	require.Nil(t, shared[0].Private)
	_, _, err = r.Source(ctx, cfg, "user", id, u.ID+1)
	require.NoError(t, err)
	_, _, err = r.Source(ctx, cfg, "mine", id, u.ID)
	require.NoError(t, err)
	require.NoError(t, r.SetVisibility(ctx, cfg, u.ID, id, false))
	_, _, err = r.Source(ctx, cfg, "user", id, u.ID+1)
	require.ErrorIs(t, err, service.ErrPelicanSelfSource)
	hidden, err := r.List(ctx, cfg, service.PelicanSelfQuery{Grouped: true, Limit: 4})
	require.NoError(t, err)
	require.Empty(t, hidden)
}
