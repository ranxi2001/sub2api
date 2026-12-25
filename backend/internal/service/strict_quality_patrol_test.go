package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func strictResult(verdict string, reasoning *int) *ScheduledTestResult {
	result := &ScheduledTestResult{Status: "success", PelicanConfig: &PelicanTestConfig{ReasoningTokens: reasoning}}
	switch verdict {
	case "correct":
		result.QualityJudgment = &QualityJudgment{Verdict: "correct", Reason: "test"}
	case "incorrect":
		result.Status = "failed"
		result.ErrorMessage = "answer_mismatch"
		result.QualityJudgment = &QualityJudgment{Verdict: "incorrect", Reason: "test"}
	case "transport":
		result.Status = "failed"
		result.ErrorMessage = "API returned 503: unavailable"
		result.PelicanConfig.ReasoningTokens = nil
	}
	return result
}

func strictResults(policy *QualityPolicy, results ...*ScheduledTestResult) []*ScheduledTestResult {
	for _, result := range results {
		result.PelicanConfig.Quality = policy
	}
	return results
}

func reasoningPtr(value int) *int { return &value }

func TestStrictQualityOutcomeDualStandard(t *testing.T) {
	policy := &QualityPolicy{Action: "remove_groups", MinCorrect: 7, MinReasoningTokens: 50}
	high := reasoningPtr(100)
	low := reasoningPtr(30)

	t.Run("both legs pass with one wrong answer at the floor", func(t *testing.T) {
		results := strictResults(policy,
			strictResult("correct", high), strictResult("correct", high), strictResult("correct", high),
			strictResult("correct", high), strictResult("correct", high), strictResult("correct", high),
			strictResult("correct", high), strictResult("incorrect", high))
		require.Equal(t, "passed", qualityRoundOutcome(results))
	})
	t.Run("correct count below floor with wrong answers fails", func(t *testing.T) {
		results := strictResults(policy,
			strictResult("correct", high), strictResult("correct", high), strictResult("correct", high),
			strictResult("correct", high), strictResult("correct", high), strictResult("correct", high),
			strictResult("incorrect", high), strictResult("incorrect", high))
		require.Equal(t, "failed", qualityRoundOutcome(results))
	})
	t.Run("correct answers with cut reasoning fail the reasoning leg", func(t *testing.T) {
		results := strictResults(policy,
			strictResult("correct", low), strictResult("correct", low), strictResult("correct", low),
			strictResult("correct", low), strictResult("correct", low), strictResult("correct", low),
			strictResult("correct", low), strictResult("correct", low))
		require.Equal(t, "failed", qualityRoundOutcome(results))
	})
	t.Run("unreported reasoning is inconclusive, never a pass or a failure", func(t *testing.T) {
		results := strictResults(policy,
			strictResult("correct", nil), strictResult("correct", nil), strictResult("correct", nil),
			strictResult("correct", nil), strictResult("correct", nil), strictResult("correct", nil),
			strictResult("correct", nil), strictResult("correct", nil))
		require.Equal(t, "inconclusive", qualityRoundOutcome(results))
	})
	t.Run("shortfall without any wrong answer stays inconclusive", func(t *testing.T) {
		results := strictResults(policy,
			strictResult("correct", high), strictResult("correct", high), strictResult("correct", high),
			strictResult("correct", high), strictResult("correct", high),
			strictResult("transport", nil), strictResult("transport", nil), strictResult("transport", nil))
		require.Equal(t, "inconclusive", qualityRoundOutcome(results))
	})
	t.Run("no answered sample is inconclusive", func(t *testing.T) {
		results := strictResults(policy, strictResult("transport", nil), strictResult("transport", nil))
		require.Equal(t, "inconclusive", qualityRoundOutcome(results))
	})
	t.Run("reasoning leg disabled only needs the count floor", func(t *testing.T) {
		countOnly := &QualityPolicy{Action: "remove_groups", MinCorrect: 7}
		results := strictResults(countOnly,
			strictResult("correct", nil), strictResult("correct", nil), strictResult("correct", nil),
			strictResult("correct", nil), strictResult("correct", nil), strictResult("correct", nil),
			strictResult("correct", nil), strictResult("incorrect", nil))
		require.Equal(t, "passed", qualityRoundOutcome(results))
	})
	t.Run("legacy policy keeps the all-or-nothing outcome", func(t *testing.T) {
		legacy := &QualityPolicy{Action: "remove_groups"}
		results := strictResults(legacy, strictResult("correct", nil), strictResult("incorrect", nil))
		require.Equal(t, "failed", qualityRoundOutcome(results))
	})
}

func TestMedianReasoningTokens(t *testing.T) {
	require.Equal(t, 0, medianReasoningTokens(nil))
	require.Equal(t, 42, medianReasoningTokens([]int{42}))
	require.Equal(t, 20, medianReasoningTokens([]int{30, 10, 20}))
	require.Equal(t, 25, medianReasoningTokens([]int{40, 10, 20, 30}))
}

func TestStrictPatrolPlanShape(t *testing.T) {
	cfg := DefaultStrictQualityPatrolConfig()
	cfg.GroupIDs = []int64{238}
	cfg.ModelID = "gpt-6.3-astra"
	plan := strictPatrolPlan(&cfg, 238, 99)
	require.Equal(t, int64(99), plan.AccountID)
	require.Equal(t, "gpt-6.3-astra", plan.ModelID)
	require.True(t, plan.Enabled)
	require.NotNil(t, plan.PelicanConfig)
	require.Equal(t, "candy", plan.PelicanConfig.QuestionKind)
	require.Equal(t, CandyPrompt, plan.PelicanConfig.Prompt)
	require.Equal(t, int64(238), plan.PelicanConfig.StrictPatrolGroupID)
	q := plan.PelicanConfig.Quality
	require.NotNil(t, q)
	// Hard constraint: the patrol only ever removes the account from the
	// patrolled group; it must never disable scheduling (the account may
	// serve other groups).
	require.Equal(t, "remove_groups", q.Action)
	require.Equal(t, []int64{238}, q.RemoveGroupIDs)
	require.True(t, q.AutoRestore)
	require.Equal(t, "21", q.ExpectedAnswer)
	require.Equal(t, cfg.MinCorrect, q.MinCorrect)
	require.Equal(t, cfg.MinReasoningTokens, q.MinReasoningTokens)
	require.Equal(t, 2, q.ConfirmRounds, "default patrol requires two consecutive failed rounds")
	require.NoError(t, validateQualityPolicy(plan))
}

func TestStrictPatrolConfigValidation(t *testing.T) {
	base := DefaultStrictQualityPatrolConfig()
	base.Enabled = true
	base.GroupIDs = []int64{5}
	base.ModelID = "gpt-6.3-astra"

	valid := base
	require.NoError(t, normalizeStrictQualityPatrolConfig(&valid))
	require.Equal(t, 2, valid.ConfirmRounds)

	noGroups := base
	noGroups.GroupIDs = nil
	require.Error(t, normalizeStrictQualityPatrolConfig(&noGroups))

	tooManyCorrect := base
	tooManyCorrect.MinCorrect = tooManyCorrect.ParallelCount + 1
	require.Error(t, normalizeStrictQualityPatrolConfig(&tooManyCorrect))

	badCron := base
	badCron.CronExpression = "not a cron"
	require.Error(t, normalizeStrictQualityPatrolConfig(&badCron))

	badConfirm := base
	badConfirm.ConfirmRounds = 99
	require.Error(t, normalizeStrictQualityPatrolConfig(&badConfirm))

	disabledDraft := DefaultStrictQualityPatrolConfig()
	require.NoError(t, normalizeStrictQualityPatrolConfig(&disabledDraft), "disabled drafts save leniently")
}

func TestValidateQualityPolicyStrictThresholds(t *testing.T) {
	plan := strictPatrolPlan(&StrictQualityPatrolConfig{
		ModelID: "gpt-6.3-astra", ReasoningEffort: "low", ParallelCount: 4,
		MinCorrect: 5, CronExpression: "*/30 * * * *", MaxResults: 50,
	}, 7, 1)
	require.Error(t, validateQualityPolicy(plan), "min correct above the sample count is rejected")

	plan.PelicanConfig.Quality.MinCorrect = 4
	plan.PelicanConfig.QuestionKind = "pelican"
	require.Error(t, validateQualityPolicy(plan), "strict thresholds require the candy question")

	observe := strictPatrolPlan(&StrictQualityPatrolConfig{
		ModelID: "gpt-6.3-astra", ParallelCount: 4, MinCorrect: 3, CronExpression: "*/30 * * * *", MaxResults: 50,
	}, 7, 1)
	observe.PelicanConfig.Quality.Action = QualityActionObserveOnly
	observe.PelicanConfig.Quality.ConfirmRounds = 3
	require.NoError(t, validateQualityPolicy(observe))
	require.Zero(t, observe.PelicanConfig.Quality.ConfirmRounds, "confirmation only applies to membership/scheduling actions")
}

// --- sync fakes ---

type patrolSettings struct {
	SettingRepository
	values map[string]string
}

func (s *patrolSettings) GetValue(_ context.Context, key string) (string, error) {
	value, ok := s.values[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return value, nil
}
func (s *patrolSettings) Set(_ context.Context, key, value string) error {
	s.values[key] = value
	return nil
}

type patrolPlanRepo struct {
	ScheduledTestPlanRepository
	plans  map[int64]*ScheduledTestPlan
	states map[int64]bool
	nextID int64
}

func newPatrolPlanRepo() *patrolPlanRepo {
	return &patrolPlanRepo{plans: map[int64]*ScheduledTestPlan{}, states: map[int64]bool{}}
}
func (r *patrolPlanRepo) Create(_ context.Context, plan *ScheduledTestPlan) (*ScheduledTestPlan, error) {
	r.nextID++
	stored := *plan
	stored.ID = r.nextID
	r.plans[stored.ID] = &stored
	return &stored, nil
}
func (r *patrolPlanRepo) ListQualityPlans(context.Context) ([]*ScheduledTestPlan, error) {
	out := []*ScheduledTestPlan{}
	for _, plan := range r.plans {
		out = append(out, plan)
	}
	return out, nil
}
func (r *patrolPlanRepo) Update(_ context.Context, plan *ScheduledTestPlan) (*ScheduledTestPlan, error) {
	stored := *plan
	r.plans[plan.ID] = &stored
	return &stored, nil
}
func (r *patrolPlanRepo) Delete(_ context.Context, id int64) error {
	delete(r.plans, id)
	delete(r.states, id)
	return nil
}
func (r *patrolPlanRepo) HasQualityState(_ context.Context, planID int64) (bool, error) {
	return r.states[planID], nil
}

type patrolTemplateRepo struct {
	QualityRuleTemplateRepository
	byGroup map[int64][]QualityTemplateAccount
}

func (r *patrolTemplateRepo) MatchingAccounts(_ context.Context, filter QualityRuleAccountFilter) ([]QualityTemplateAccount, error) {
	return r.byGroup[QualityTemplateGroupID(filter)], nil
}

func patrolService(t *testing.T, plans *patrolPlanRepo, templates *patrolTemplateRepo, accounts map[int64]*Account) *ScheduledTestService {
	t.Helper()
	svc := NewScheduledTestService(plans, &pelicanResults{})
	svc.templateRepo = templates
	svc.settings = &patrolSettings{values: map[string]string{}}
	svc.accountTests = &AccountTestService{accountRepo: &patrolAccountRepo{accounts: accounts}}
	svc.qualityModels = svc.accountQualityModels
	return svc
}

type patrolAccountRepo struct {
	AccountRepository
	accounts map[int64]*Account
}

func (r *patrolAccountRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	if account, ok := r.accounts[id]; ok {
		return account, nil
	}
	return nil, ErrAccountNotFound
}

func patrolAccount(id int64) *Account {
	return &Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"gpt-6.3-astra": "gpt-6.3-astra"}}}
}

func savePatrolConfig(t *testing.T, svc *ScheduledTestService, cfg StrictQualityPatrolConfig) {
	t.Helper()
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	settings, ok := svc.settings.(*patrolSettings)
	require.True(t, ok)
	settings.values[SettingKeyStrictQualityPatrol] = string(raw)
}

func enabledPatrolConfig() StrictQualityPatrolConfig {
	cfg := DefaultStrictQualityPatrolConfig()
	cfg.Enabled = true
	cfg.GroupIDs = []int64{10}
	cfg.ModelID = "gpt-6.3-astra"
	return cfg
}

func TestStrictQualityPatrolMissingSetting(t *testing.T) {
	ctx := context.Background()
	plans := newPatrolPlanRepo()
	svc := patrolService(t, plans, nil, nil)

	cfg, err := svc.GetStrictQualityPatrol(ctx)
	require.NoError(t, err)
	require.Equal(t, DefaultStrictQualityPatrolConfig(), *cfg)

	// A missing setting must not retire a plan left by an earlier configuration.
	saved := enabledPatrolConfig()
	plan, err := plans.Create(ctx, strictPatrolPlan(&saved, 10, 101))
	require.NoError(t, err)
	require.NoError(t, svc.SyncStrictQualityPatrol(ctx))
	require.Contains(t, plans.plans, plan.ID)
}

func TestSyncStrictQualityPatrolExpandsGroupMembers(t *testing.T) {
	plans := newPatrolPlanRepo()
	templates := &patrolTemplateRepo{byGroup: map[int64][]QualityTemplateAccount{
		10: {{ID: 101}, {ID: 102}},
	}}
	svc := patrolService(t, plans, templates, map[int64]*Account{101: patrolAccount(101), 102: patrolAccount(102)})
	savePatrolConfig(t, svc, enabledPatrolConfig())

	require.NoError(t, svc.SyncStrictQualityPatrol(context.Background()))
	require.Len(t, plans.plans, 2, "every member account of the selected group gets a plan")
	for _, plan := range plans.plans {
		require.Equal(t, int64(10), plan.PelicanConfig.StrictPatrolGroupID)
		require.Equal(t, "remove_groups", plan.PelicanConfig.Quality.Action)
		require.Equal(t, []int64{10}, plan.PelicanConfig.Quality.RemoveGroupIDs)
	}

	// A second sync is a no-op: no duplicates, no churn.
	require.NoError(t, svc.SyncStrictQualityPatrol(context.Background()))
	require.Len(t, plans.plans, 2)
}

func TestSyncStrictQualityPatrolSkipsAccountsWithOtherRules(t *testing.T) {
	plans := newPatrolPlanRepo()
	other := &ScheduledTestPlan{AccountID: 101, ModelID: "gpt-6.3-astra", CronExpression: "*/30 * * * *",
		PelicanConfig: &PelicanTestConfig{QuestionKind: "candy", Quality: &QualityPolicy{Action: QualityActionObserveOnly, ExpectedAnswer: "21"}}}
	_, err := plans.Create(context.Background(), other)
	require.NoError(t, err)
	templates := &patrolTemplateRepo{byGroup: map[int64][]QualityTemplateAccount{10: {{ID: 101}, {ID: 102}}}}
	svc := patrolService(t, plans, templates, map[int64]*Account{101: patrolAccount(101), 102: patrolAccount(102)})
	savePatrolConfig(t, svc, enabledPatrolConfig())

	require.NoError(t, svc.SyncStrictQualityPatrol(context.Background()))
	require.Len(t, plans.plans, 2, "only the unclaimed account gets a patrol plan")
	for _, plan := range plans.plans {
		if plan.AccountID == 101 {
			require.Zero(t, plan.PelicanConfig.StrictPatrolGroupID, "the existing rule is left alone")
		}
	}
}

func TestSyncStrictQualityPatrolRetiresAndKeepsOwnedPlans(t *testing.T) {
	plans := newPatrolPlanRepo()
	templates := &patrolTemplateRepo{byGroup: map[int64][]QualityTemplateAccount{10: {{ID: 101}, {ID: 102}}}}
	svc := patrolService(t, plans, templates, map[int64]*Account{101: patrolAccount(101), 102: patrolAccount(102)})
	savePatrolConfig(t, svc, enabledPatrolConfig())
	require.NoError(t, svc.SyncStrictQualityPatrol(context.Background()))
	require.Len(t, plans.plans, 2)
	ids := map[int64]int64{}
	for id, plan := range plans.plans {
		ids[plan.AccountID] = id
	}

	// Account 102 leaves the group; account 101's plan owns a removal.
	templates.byGroup[10] = []QualityTemplateAccount{{ID: 101}}
	plans.states[ids[101]] = true
	require.NoError(t, svc.SyncStrictQualityPatrol(context.Background()))
	_, kept := plans.plans[ids[101]]
	_, retired := plans.plans[ids[102]]
	require.True(t, kept, "a plan owning a removal survives so auto-restore can still fire")
	require.False(t, retired, "a plan whose account left the group is retired")

	// Disabling the patrol pauses (not deletes) the plan that owns a removal.
	cfg := enabledPatrolConfig()
	cfg.Enabled = false
	savePatrolConfig(t, svc, cfg)
	require.NoError(t, svc.SyncStrictQualityPatrol(context.Background()))
	plan, ok := plans.plans[ids[101]]
	require.True(t, ok)
	require.False(t, plan.Enabled)
}

func TestSyncStrictQualityPatrolAppliesConfigChanges(t *testing.T) {
	plans := newPatrolPlanRepo()
	templates := &patrolTemplateRepo{byGroup: map[int64][]QualityTemplateAccount{10: {{ID: 101}}}}
	svc := patrolService(t, plans, templates, map[int64]*Account{101: patrolAccount(101)})
	savePatrolConfig(t, svc, enabledPatrolConfig())
	require.NoError(t, svc.SyncStrictQualityPatrol(context.Background()))
	require.Len(t, plans.plans, 1)
	var planID int64
	for id := range plans.plans {
		planID = id
	}

	cfg := enabledPatrolConfig()
	cfg.MinCorrect = 6
	cfg.ConfirmRounds = 3
	savePatrolConfig(t, svc, cfg)
	require.NoError(t, svc.SyncStrictQualityPatrol(context.Background()))
	require.Len(t, plans.plans, 1)
	updated := plans.plans[planID]
	require.Equal(t, 6, updated.PelicanConfig.Quality.MinCorrect)
	require.Equal(t, 3, updated.PelicanConfig.Quality.ConfirmRounds)
}

func TestUpdateStrictQualityPatrolRoundTrip(t *testing.T) {
	plans := newPatrolPlanRepo()
	templates := &patrolTemplateRepo{byGroup: map[int64][]QualityTemplateAccount{}}
	svc := patrolService(t, plans, templates, map[int64]*Account{})

	cfg := enabledPatrolConfig()
	saved, err := svc.UpdateStrictQualityPatrol(context.Background(), &cfg)
	require.NoError(t, err)
	require.True(t, saved.Enabled)
	require.False(t, saved.UpdatedAt.IsZero())
	require.WithinDuration(t, time.Now(), saved.UpdatedAt, time.Minute)

	loaded, err := svc.GetStrictQualityPatrol(context.Background())
	require.NoError(t, err)
	require.Equal(t, saved.GroupIDs, loaded.GroupIDs)
	require.Equal(t, saved.MinCorrect, loaded.MinCorrect)
	require.Equal(t, saved.ConfirmRounds, loaded.ConfirmRounds)

	invalid := enabledPatrolConfig()
	invalid.GroupIDs = nil
	_, err = svc.UpdateStrictQualityPatrol(context.Background(), &invalid)
	require.Error(t, err)
}
