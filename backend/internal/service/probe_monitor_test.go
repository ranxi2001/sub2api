package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestDogClassify(t *testing.T) {
	for _, sample := range []struct{ text, want string }{
		{"大狗叫", "dog"}, {"大狗 叫", "dog"}, {"大狗～叫！", "dog"}, {"大狗大狗", "dog"}, {"大狗大狗叫叫叫", "dog"}, {"大狗大狗大狗叫", "dog"}, {"大狗狗叫", "dog"}, {"大狗叫叫", "dog"}, {"叮咚鸡", "other"}, {"咯咯哒", "other"}, {"我在呢", "wozai"}, {"叮咚，我在！", "wozai"}, {"我在这里", "wozai"}, {"我在啦", "wozai"}, {"我在，🐶大！狗🐕叫", "dog"}, {"大狗A叫", "other"}, {"我 在", "other"},
	} {
		require.Equal(t, sample.want, dogClassify(sample.text), sample.text)
	}
	require.Equal(t, "叮咚鸡", intelligenceTestPrompt(&PelicanTestConfig{QuestionKind: QualityDogQuestionKind, Quality: &QualityPolicy{}}))
}

func TestDogStreamEvidence(t *testing.T) {
	for _, sample := range []struct {
		protocol, raw string
		complete      bool
	}{
		{"openai", `{"type":"response.completed","response":{"status":"completed"}}`, true},
		{"openai", `{"type":"response.incomplete"}`, false},
		{"openai", `{"type":"response.completed","response":{"incomplete_details":{}}}`, false},
		{"chat", `{"choices":[{"finish_reason":"stop"}]}`, true},
		{"chat", `{"choices":[{"finish_reason":"length"}]}`, false},
		{"chat", `{}`, false},
	} {
		evidence := &DogEvidence{}
		evidence.Protocol = sample.protocol
		data := gjson.Parse(sample.raw)
		evidence.observe(data, data.Get("type").String())
		evidence.Complete = evidence.complete && !evidence.interrupted
		require.Equal(t, sample.complete, evidence.Complete)
		result := &ScheduledTestResult{PelicanConfig: &PelicanTestConfig{Dog: evidence}, Status: "success", ResponseText: "大狗叫"}
		judgment := dogJudgment(result)
		require.Equal(t, "dog-bark-v1", judgment.RulesVersion)
		if !sample.complete {
			require.Equal(t, "unknown", judgment.Verdict)
			continue
		}
		require.Equal(t, "correct", judgment.Verdict)
		result.ResponseText = "我在呢"
		require.Equal(t, "wozai", dogJudgment(result).Reason)
		result.ResponseText = "咯咯哒"
		require.Equal(t, "incorrect", dogJudgment(result).Verdict)
	}
}

func TestProbeScoring(t *testing.T) {
	now := time.Now()
	sample := func(kind, verdict, reason string, latency int64) *ScheduledTestResult {
		return &ScheduledTestResult{StartedAt: now, LatencyMs: latency, Status: "success", PelicanConfig: &PelicanTestConfig{ProbeMonitor: true, Caliber: ProbeDirectSerial, QuestionKind: kind}, QualityJudgment: &QualityJudgment{Verdict: verdict, Reason: reason}}
	}
	dog := sample("dog", "correct", "dog", 3000)
	state := &ProbeState{}
	scoreProbe(state, []*ScheduledTestResult{dog}, 20, now)
	require.Equal(t, 100., state.Score)
	dog.LatencyMs = 6500
	scoreProbe(state, []*ScheduledTestResult{dog}, 20, now)
	require.Equal(t, 93.75, state.Score)
	dog.LatencyMs = 10000
	scoreProbe(state, []*ScheduledTestResult{dog}, 20, now)
	require.Equal(t, 87.5, state.Score)
	dog.LatencyMs = 3000
	pool := sample("dog", "correct", "dog", 10000)
	pool.PelicanConfig.Caliber = "gateway_pool_concurrent"
	scoreProbe(state, []*ScheduledTestResult{pool, sample("ciallo", "correct", "matched", 3000), dog, sample("dog", "unknown", "incomplete", 3000), sample("dog", "incorrect", "other", 3000), dog}, 2, now)
	require.Equal(t, 2, state.DogValidSamples)
	require.Equal(t, 0.5, state.DogRate)
	require.Equal(t, 0.75, state.SuccessRate)
	require.Equal(t, 67.5, state.Score)
	require.Len(t, state.ScoreHistory, 1)
	scoreProbe(state, []*ScheduledTestResult{dog}, 20, now.Add(7*24*time.Hour))
	require.Len(t, state.ScoreHistory, 1)
	require.Equal(t, "matched", state.CialloVerdict)
	for score, grade := range map[float64]string{85: "healthy", 84.99: "attention", 70: "attention", 69.99: "suspected", 50: "suspected", 49.99: "degraded"} {
		require.Equal(t, grade, probeGrade(score))
	}
}

func TestProbeScheduling(t *testing.T) {
	now := time.Unix(1800000000, 0)
	cfg := DefaultProbeMonitorConfig()
	require.Equal(t, "manual", cfg.DeepMode)
	require.Equal(t, 60, cfg.IntervalSeconds)
	buckets := map[int64]bool{}
	for id := int64(1); id <= 1000; id++ {
		next := firstProbeRun(id, 60, now)
		require.True(t, next.After(now))
		require.LessOrEqual(t, next.Sub(now), time.Minute)
		require.Equal(t, next.Add(time.Minute), firstProbeRun(id, 60, next))
		buckets[next.Unix()%60] = true
	}
	require.Len(t, buckets, 60)
	require.False(t, cfg.DueCiallo(59, nil, now))
	require.True(t, cfg.DueCiallo(60, nil, now))
	require.False(t, cfg.DueCiallo(120, &now, now.Add(time.Hour-time.Millisecond)))
	require.True(t, cfg.DueCiallo(120, &now, now.Add(time.Hour)))
	runner := &ScheduledTestRunnerService{}
	require.Equal(t, 3, runner.reserveProbeWorkers(cfg.MaxConcurrency, 3))
	require.Equal(t, 1, runner.reserveProbeWorkers(cfg.MaxConcurrency, 8))
	require.Zero(t, runner.reserveProbeWorkers(cfg.MaxConcurrency, 4))
	for _, interval := range []int{29, 601} {
		cfg.IntervalSeconds = interval
		require.Error(t, cfg.normalize())
	}
}

type probeTestRepo struct {
	*patrolPlanRepo
	ProbeRepository
}

func (repo *probeTestRepo) ListProbePlans(context.Context, *time.Time, int) ([]*ScheduledTestPlan, error) {
	return repo.ListQualityPlans(context.Background())
}

func TestProbeSync(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, (*ScheduledTestService)(nil).SyncProbeMonitor(ctx))
	repo := &probeTestRepo{patrolPlanRepo: newPatrolPlanRepo()}
	groups := &patrolTemplateRepo{byGroup: map[int64][]QualityTemplateAccount{1: {{ID: 11}, {ID: 22}}, 2: {{ID: 11}}}}
	svc := patrolService(t, repo.patrolPlanRepo, groups, nil)
	svc.planRepo = repo
	cfg := DefaultProbeMonitorConfig()
	cfg.Enabled = true
	cfg.GroupIDs = []int64{1, 2}
	require.NoError(t, svc.UpdateProbeMonitor(ctx, cfg))
	require.Len(t, repo.plans, 2)
	first := repo.plans[1]
	require.Nil(t, first.PelicanConfig.Quality)
	require.Equal(t, 1, first.PelicanConfig.ParallelCount)
	require.NoError(t, svc.SyncProbeMonitor(ctx))
	require.Same(t, first, repo.plans[1])
	require.Equal(t, int64(2), repo.nextID)
	cfg.GroupIDs = []int64{2}
	cfg.IntervalSeconds = 30
	require.NoError(t, svc.UpdateProbeMonitor(ctx, cfg))
	require.Len(t, repo.plans, 1)
	for _, plan := range repo.plans {
		require.Equal(t, "@every 30s", plan.CronExpression)
		require.Equal(t, int64(11), plan.AccountID)
	}
	cfg.Enabled = false
	require.NoError(t, svc.UpdateProbeMonitor(ctx, cfg))
	require.Empty(t, repo.plans)
}
