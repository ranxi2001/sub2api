//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPelicanQuestionFrozenRounds(t *testing.T) {
	plan := &PelicanTestConfig{QuestionKind: "pelican", PromptMode: PelicanPromptModeRandom, ParallelCount: 3}
	for index := range pelicanQuestionBank {
		calls := 0
		round := builtinPelicanQuestionBank().freeze(plan, "round", func(size int) int {
			calls++
			require.Equal(t, len(pelicanQuestionBank), size)
			return index
		})
		for range 3 {
			account := *round
			require.Equal(t, pelicanQuestionBank[index].id, account.PelicanQuestion.ID)
			require.Equal(t, round.ActualPrompt, intelligenceTestPrompt(&account))
		}
		require.Equal(t, 1, calls)
		require.Len(t, round.PelicanQuestion.Criteria, 4)
		require.Contains(t, round.ActualPrompt, PelicanDeliveryContract)
		body, err := json.Marshal(round)
		require.NoError(t, err)
		var saved PelicanTestConfig
		require.NoError(t, json.Unmarshal(body, &saved))
		require.Equal(t, round, &saved)
	}
	require.Empty(t, plan.Prompt)
	require.Nil(t, plan.PelicanQuestion)
	first := builtinPelicanQuestionBank().freeze(plan, "one", func(int) int { return 0 })
	next := builtinPelicanQuestionBank().freeze(plan, "two", func(int) int { return 1 })
	require.NotEqual(t, first.PelicanQuestion.ID, next.PelicanQuestion.ID)
}

func TestPelicanQuestionLegacyCustomAndManualIdentity(t *testing.T) {
	for _, mode := range []string{"", "custom"} {
		cfg := builtinPelicanQuestionBank().freeze(&PelicanTestConfig{Prompt: "my custom SVG", PromptMode: mode}, "round", func(int) int { t.Fatal("custom must not select"); return 0 })
		require.Equal(t, "my custom SVG", cfg.Prompt)
		require.Nil(t, cfg.PelicanQuestion)
	}
	manual := builtinPelicanQuestionBank().freeze(&PelicanTestConfig{PromptMode: PelicanPromptModeRandom}, "manual:00000000000000000000000000000000", nil)
	svc := &AccountTestService{pelicanBank: &testPelicanBank{}}
	resolved, err := svc.ResolveManualPelicanQuestion(t.Context(), manual.PelicanQuestion)
	require.NoError(t, err)
	require.Equal(t, manual.PelicanQuestion, resolved.PelicanQuestion)
	manual.PelicanQuestion.Version = "future"
	_, err = svc.ResolveManualPelicanQuestion(t.Context(), manual.PelicanQuestion)
	require.Error(t, err)
}

func TestPelicanRandomScheduleValidation(t *testing.T) {
	for _, kind := range []string{"", "pelican"} {
		plan := pelicanPlan()
		plan.PelicanConfig.QuestionKind = kind
		plan.PelicanConfig.PromptMode = PelicanPromptModeRandom
		plan.PelicanConfig.Prompt = ""
		plan.PelicanConfig.PelicanQuestion = &PelicanQuestion{ID: "untrusted"}
		plan.PelicanConfig.ActualPrompt = "untrusted"
		_, err := nextPlanRun(plan, time.Now())
		require.NoError(t, err)
		require.Nil(t, plan.PelicanConfig.PelicanQuestion)
		require.Empty(t, plan.PelicanConfig.ActualPrompt)
	}
	for _, cfg := range []*PelicanTestConfig{
		{PromptMode: "typo"},
		{PromptMode: PelicanPromptModeRandom, QuestionKind: "candy"},
		{PromptMode: PelicanPromptModeRandom, Quality: &QualityPolicy{}},
	} {
		require.Error(t, validatePelicanPromptMode(cfg))
	}
}

func TestPelicanRandomScheduledAccountsShareDueRound(t *testing.T) {
	due := time.Date(2026, 11, 11, 8, 0, 0, 0, time.UTC)
	var expected *PelicanQuestion
	for _, id := range []int64{41, 42} {
		plans, results := &pelicanPlanRepo{}, &pelicanResults{}
		store := &testPelicanBank{}
		runner := &ScheduledTestRunnerService{planRepo: plans, scheduledSvc: NewScheduledTestService(plans, results), accountTestSvc: &AccountTestService{pelicanBank: store}}
		plan := pelicanPlan()
		plan.AccountID, plan.NextRunAt = id, &due
		plan.PelicanConfig.PromptMode = PelicanPromptModeRandom
		plan.PelicanConfig.Prompt = ""
		original := plan.PelicanConfig
		runner.runPelican = func(_ context.Context, _ int64, _ string, cfg *PelicanTestConfig) (*ScheduledTestResult, error) {
			return &ScheduledTestResult{Status: "success", ResponseText: "<svg></svg>"}, nil
		}
		require.True(t, runner.runPelicanPlan(context.Background(), plan))
		require.Len(t, results.results, 2)
		require.Equal(t, []time.Time{due}, store.reads)
		for _, result := range results.results {
			require.NotNil(t, result.PelicanConfig.PelicanQuestion)
			if expected == nil {
				expected = result.PelicanConfig.PelicanQuestion
			}
			require.Equal(t, expected, result.PelicanConfig.PelicanQuestion)
			require.Equal(t, intelligenceTestPrompt(result.PelicanConfig), result.PelicanConfig.ActualPrompt)
		}
		require.Nil(t, original.PelicanQuestion)
		require.Empty(t, original.Prompt)
	}
}

func TestPelicanRandomGroupSamplesShareQuestion(t *testing.T) {
	plan := groupTestPlan(2)
	plan.PelicanConfig.PromptMode = PelicanPromptModeRandom
	due := groupTestNow.Add(-time.Minute)
	plan.NextRunAt = &due
	repo := newGroupTestRepoFake(plan)
	router := &groupTestRouterFake{steps: []routeStep{{account: account(11, "fixture-a")}, {account: account(12, "fixture-b")}}}
	svc, _ := newGroupTestService(repo, router, func(_ context.Context, _ int64, _ string, cfg *PelicanTestConfig) (*ScheduledTestResult, error) {
		return &ScheduledTestResult{Status: "success", ResponseText: "<svg></svg>"}, nil
	})
	store := &testPelicanBank{}
	svc.testSvc = &AccountTestService{pelicanBank: store}
	svc.runScheduled(context.Background(), plan, groupTestNow)
	require.Equal(t, []time.Time{due}, store.reads)
	require.Len(t, repo.results, 2)
	expected := builtinPelicanQuestionBank().freeze(&PelicanTestConfig{PromptMode: PelicanPromptModeRandom}, "scheduled:"+due.UTC().Format(time.RFC3339Nano), nil)
	for _, result := range repo.results {
		require.Equal(t, expected.PelicanQuestion, result.PelicanConfig.PelicanQuestion)
		require.Equal(t, expected.ActualPrompt, result.PelicanConfig.ActualPrompt)
	}
}

type testPelicanBank struct {
	bank       *PelicanQuestionBank
	reads      []time.Time
	err        error
	publishErr error
}

func (r *testPelicanBank) BankAt(_ context.Context, at time.Time) (*PelicanQuestionBank, error) {
	r.reads = append(r.reads, at)
	return r.bank, r.err
}

func (r *testPelicanBank) Publish(_ context.Context, bank *PelicanQuestionBank) error {
	if r.publishErr != nil {
		return r.publishErr
	}
	r.bank = bank
	return nil
}

func TestPelicanManualAndBankEditsAlwaysReadLatest(t *testing.T) {
	ctx := t.Context()
	store := &testPelicanBank{bank: &PelicanQuestionBank{Revision: 7, Questions: []PelicanQuestionEntry{
		{ID: "fish", Prompt: "old drawing", Criteria: []string{"PRIVATE_OLD_RUBRIC"}},
	}}}
	svc := &AccountTestService{pelicanBank: store}
	old, err := svc.NewPelicanQuestion(ctx)
	require.NoError(t, err)
	due := groupTestNow.Add(-time.Minute)
	_, err = svc.pelicanBankForPlan(ctx, &PelicanTestConfig{PromptMode: PelicanPromptModeRandom}, due)
	require.NoError(t, err)
	store.bank = &PelicanQuestionBank{Revision: 8, Questions: []PelicanQuestionEntry{
		{ID: "fish", Prompt: "latest drawing", Criteria: []string{"PRIVATE_LATEST_RUBRIC"}},
	}}
	latest, err := svc.NewPelicanQuestion(ctx)
	require.NoError(t, err)
	require.Equal(t, "svg-motion-admin-v8", latest.PelicanQuestion.Version)
	require.Equal(t, "latest drawing\n\n"+PelicanDeliveryContract, latest.ActualPrompt)
	require.NotContains(t, latest.ActualPrompt, "PRIVATE_")
	_, err = svc.ResolveManualPelicanQuestion(ctx, old.PelicanQuestion)
	require.Error(t, err)
	forged := *latest.PelicanQuestion
	forged.Prompt, forged.Criteria = "client text", []string{"CLIENT_RUBRIC"}
	rebuilt, err := svc.ResolveManualPelicanQuestion(ctx, &forged)
	require.NoError(t, err)
	require.Equal(t, latest, rebuilt)
	_, err = svc.UpdatePelicanQuestionBank(ctx, PelicanQuestionBank{Revision: 7, Questions: []PelicanQuestionEntry{{ID: "fish", Prompt: "stale editor"}}})
	require.ErrorIs(t, err, ErrPelicanBankConflict)
	// A competing publication after the service's revision check must still
	// propagate the repository CAS conflict and preserve the stored revision.
	store.publishErr = ErrPelicanBankConflict
	_, err = svc.UpdatePelicanQuestionBank(ctx, PelicanQuestionBank{Revision: 8, Questions: []PelicanQuestionEntry{{ID: "fish", Prompt: "racing editor"}}})
	require.ErrorIs(t, err, ErrPelicanBankConflict)
	require.EqualValues(t, 8, store.bank.Revision)
	require.Equal(t, "latest drawing", store.bank.Questions[0].Prompt)
	require.Equal(t, []time.Time{{}, due, {}, {}, {}, {}, {}}, store.reads)
}

func TestPelicanBankEditAndManualSnapshot(t *testing.T) {
	ctx := t.Context()
	store := &testPelicanBank{}
	svc := &AccountTestService{pelicanBank: store}
	defaults, err := svc.PelicanQuestionBank(ctx, time.Time{})
	require.NoError(t, err)
	require.Len(t, defaults.Questions, 4)
	require.Zero(t, defaults.Revision)
	unchanged, err := svc.UpdatePelicanQuestionBank(ctx, *defaults)
	require.NoError(t, err)
	require.Zero(t, unchanged.Revision)
	require.Nil(t, store.bank)
	old, err := svc.NewPelicanQuestion(ctx)
	require.NoError(t, err)
	require.Equal(t, "builtin:svg-motion", old.PelicanQuestion.Source)
	require.Equal(t, "svg-motion-v1", old.PelicanQuestion.Version)

	// Replace the defaults with one new entry, then edit it in place.
	created, err := svc.UpdatePelicanQuestionBank(ctx, PelicanQuestionBank{Questions: []PelicanQuestionEntry{
		{Prompt: "  画一条游动的鱼  ", Criteria: []string{" 鱼尾摆动 ", "", "鱼尾摆动"}},
	}})
	require.NoError(t, err)
	require.Equal(t, int64(1), created.Revision)
	id := created.Questions[0].ID
	require.NotEmpty(t, id)
	_, err = svc.ResolveManualPelicanQuestion(ctx, old.PelicanQuestion)
	require.Error(t, err)
	manual, err := svc.NewPelicanQuestion(ctx)
	require.NoError(t, err)
	require.Equal(t, "画一条游动的鱼\n\n"+PelicanDeliveryContract, manual.ActualPrompt)
	require.Equal(t, []string{"鱼尾摆动"}, manual.PelicanQuestion.Criteria)
	require.Equal(t, "admin:svg-motion", manual.PelicanQuestion.Source)
	forged := *manual.PelicanQuestion
	forged.Prompt, forged.Criteria = "other", nil
	rebuilt, err := svc.ResolveManualPelicanQuestion(ctx, &forged)
	require.NoError(t, err)
	require.Equal(t, manual, rebuilt)
	updated, err := svc.UpdatePelicanQuestionBank(ctx, PelicanQuestionBank{Revision: 1,
		Questions: []PelicanQuestionEntry{{ID: id, Prompt: "画一只蝴蝶"}}})
	require.NoError(t, err)
	require.Equal(t, id, updated.Questions[0].ID)
	require.Equal(t, "画一条游动的鱼", manual.PelicanQuestion.Prompt)
	_, err = svc.ResolveManualPelicanQuestion(ctx, manual.PelicanQuestion)
	require.Error(t, err)
	_, err = svc.UpdatePelicanQuestionBank(ctx, *created)
	require.ErrorIs(t, err, ErrPelicanBankConflict)
	next, err := svc.NewPelicanQuestion(ctx)
	require.NoError(t, err)
	require.Equal(t, "画一只蝴蝶", next.Prompt)
	require.NotEqual(t, manual.PelicanQuestion.Version, next.PelicanQuestion.Version)
	require.NotNil(t, next.PelicanQuestion.Criteria)
}

func TestPelicanBankRejectsInvalidEdits(t *testing.T) {
	store := &testPelicanBank{}
	svc := &AccountTestService{pelicanBank: store}
	for _, questions := range [][]PelicanQuestionEntry{
		nil, make([]PelicanQuestionEntry, 101), {{Prompt: "  "}}, {{Prompt: CandyPrompt}},
		{{Prompt: "duplicate"}, {Prompt: " duplicate "}},
		{{ID: "unknown", Prompt: "new"}},
		{{ID: "otter-scooter", Prompt: "one"}, {ID: "otter-scooter", Prompt: "two"}},
		{{Prompt: "hello", Criteria: []string{"one\ntwo"}}},
	} {
		_, err := svc.UpdatePelicanQuestionBank(t.Context(), PelicanQuestionBank{Questions: questions})
		require.Error(t, err)
		require.Nil(t, store.bank)
	}
}

func TestPelicanBankStorageFailureNeverIssuesOtherQuestions(t *testing.T) {
	store := &testPelicanBank{err: context.DeadlineExceeded}
	svc := &AccountTestService{pelicanBank: store}
	plan := groupTestPlan(2)
	plan.PelicanConfig.PromptMode = PelicanPromptModeRandom
	repo := newGroupTestRepoFake(plan)
	groups, _ := newGroupTestService(repo, nil, nil)
	groups.testSvc = svc
	require.ErrorIs(t, groups.RunNow(t.Context(), plan.ID), store.err)
	groups.runScheduled(t.Context(), plan, groupTestNow)
	require.Empty(t, repo.claims)
	require.Empty(t, repo.results)
	_, err := svc.NewPelicanQuestion(t.Context())
	require.ErrorIs(t, err, store.err)
	store.reads = nil
	bank, err := svc.pelicanBankForPlan(t.Context(), &PelicanTestConfig{Prompt: "custom"}, groupTestNow)
	require.NoError(t, err)
	require.Empty(t, store.reads)
	require.Nil(t, bank)
}
