//go:build integration

package repository

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOAuth429ExistingSolTasksCannotApplyDegradation(t *testing.T) {
	for _, state := range []string{"pending", "running"} {
		t.Run(state, func(t *testing.T) {
			repo, a, _ := oauth429Fixture(t, nil)
			oauth429Prime(t, repo, a.ID, "gpt-6.1-sol")
			task, err := repo.claimOAuth429(t.Context(), a.ID, "gpt-6.1-sol")
			require.NoError(t, err)
			require.NotNil(t, task)
			// Emulate a persisted task created before GPT-6 Sol was excluded.
			task.Model, task.RequestModel, task.State = "gpt-6-sol", "gpt-6-sol", state
			now := time.Now().UTC()
			for i := range service.OAuth429ConsecutiveLimit {
				task.Runs = append(task.Runs, service.OAuth429Run{ID: fmt.Sprintf("run-%d", i), ResultID: fmt.Sprintf("result-%d", i), StartedAt: now, FinishedAt: now, HTTPStatus: 429, Verdict: "rate_limited"})
			}
			raw, err := json.Marshal(task)
			require.NoError(t, err)
			// Priming creates request-dedup rows referencing the original model.
			// This historical-task fixture replaces that model, so remove only
			// its synthetic observations before changing the referenced key.
			_, err = integrationDB.ExecContext(t.Context(), `DELETE FROM oauth_429_request_dedup WHERE account_id=$1 AND model='gpt-6.1-sol'`, a.ID)
			require.NoError(t, err)
			_, err = integrationDB.ExecContext(t.Context(), `UPDATE oauth_429_tasks SET model=$2,state=$3,data=$4 WHERE account_id=$1 AND model='gpt-6.1-sol'`, a.ID, task.Model, state, string(raw))
			require.NoError(t, err)
			current, err := repo.OAuth429Current(t.Context(), task)
			require.NoError(t, err)
			require.False(t, current)
			if state == "pending" {
				claimed, err := repo.claimOAuth429(t.Context(), a.ID, task.Model)
				require.NoError(t, err)
				require.Nil(t, claimed)
			} else {
				require.NoError(t, repo.CompleteOAuth429(t.Context(), task))
			}
			var savedState string
			require.NoError(t, integrationDB.QueryRowContext(t.Context(), `SELECT state FROM oauth_429_tasks WHERE account_id=$1 AND model=$2`, a.ID, task.Model).Scan(&savedState))
			require.Equal(t, "cancelled", savedState)
			got, err := repo.GetByID(t.Context(), a.ID)
			require.NoError(t, err)
			require.False(t, got.HasOAuthDegradationAction())
			require.Equal(t, a.Concurrency, got.Concurrency)
			require.Equal(t, a.Credentials["model_mapping"], got.Credentials["model_mapping"])
		})
	}
}

func TestQuality429SolRoundsRetainErrorsWithoutDegradation(t *testing.T) {
	reviewRepo, _ := degradationPolicyFixture(t)
	account := degradationAccountFixture(t, 20, nil, nil, time.Minute)
	plans := &scheduledTestPlanRepository{db: integrationDB}
	plan, err := plans.Create(t.Context(), &service.ScheduledTestPlan{AccountID: account.ID, ModelID: "gpt-6-sol", CronExpression: "*/5 * * * *", Enabled: true, MaxResults: 100,
		PelicanConfig: &service.PelicanTestConfig{QuestionKind: "candy", Prompt: service.CandyPrompt, Quality: &service.QualityPolicy{Action: "disable_scheduling"}, ParallelCount: 1}})
	require.NoError(t, err)
	for range 3 {
		now := time.Now().UTC().Truncate(time.Microsecond)
		until := now.Add(15 * time.Minute)
		_, err = integrationDB.ExecContext(t.Context(), "UPDATE scheduled_test_plans SET next_run_at=$2 WHERE id=$1", plan.ID, now)
		require.NoError(t, err)
		plan, err = plans.GetByID(t.Context(), plan.ID)
		require.NoError(t, err)
		claimed, err := plans.ClaimPelican(t.Context(), plan, now, until, now.Add(time.Hour))
		require.NoError(t, err)
		require.True(t, claimed)
		cfg := *plan.PelicanConfig
		cfg.ModelID, cfg.QualityHTTPStatus = plan.ModelID, 429
		samples := []*service.ScheduledTestResult{{Status: "failed", ErrorMessage: "API returned 429", StartedAt: now, FinishedAt: now, PelicanConfig: &cfg}}
		_, err = plans.SaveQuality429Round(t.Context(), plan, until, samples, "inconclusive")
		require.NoError(t, err)
		require.Zero(t, samples[0].PelicanConfig.Quality429Streak)
		// Even a historical streak cannot authorize the candy retest path.
		_, err = integrationDB.ExecContext(t.Context(), `UPDATE scheduled_test_results SET pelican_config=jsonb_set(pelican_config,'{quality_429_streak}','3') WHERE plan_id=$1`, plan.ID)
		require.NoError(t, err)
		revision, err := reviewRepo.ReviewOAuthDegradationCandy(t.Context(), account.ID, service.OAuthDegradationCandyReview{PlanID: plan.ID, ModelID: plan.ModelID, LeaseUntil: until, PlanUpdatedAt: plan.UpdatedAt, StartedAt: now})
		require.NoError(t, err)
		require.Empty(t, revision)
		_, err = integrationDB.ExecContext(t.Context(), `UPDATE scheduled_test_results SET pelican_config=pelican_config-'quality_429_streak' WHERE plan_id=$1`, plan.ID)
		require.NoError(t, err)
		require.NoError(t, plans.FinishPelican(t.Context(), plan.ID, until, time.Now()))
	}
	var errors int
	require.NoError(t, integrationDB.QueryRowContext(t.Context(), `SELECT count(*) FROM scheduled_test_results WHERE plan_id=$1 AND status='failed' AND pelican_config->>'quality_http_status'='429'`, plan.ID).Scan(&errors))
	require.Equal(t, 3, errors)
	metrics, err := readAccountPerformance(t.Context(), integrationDB, []int64{account.ID}, time.Now())
	require.NoError(t, err)
	require.Zero(t, metrics[account.ID].QualitySamples)
	got, err := reviewRepo.GetByID(t.Context(), account.ID)
	require.NoError(t, err)
	require.True(t, got.Schedulable)
	require.Equal(t, account.Concurrency, got.Concurrency)
	require.False(t, got.HasOAuthDegradationAction())
}
