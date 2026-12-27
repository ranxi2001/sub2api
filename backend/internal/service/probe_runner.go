package service

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

func (cfg *ProbeMonitorConfig) DueCiallo(round int64, last *time.Time, now time.Time) bool {
	return round%int64(cfg.CialloEveryNRuns) == 0 && (last == nil || !now.Before(last.Add(time.Hour)))
}

func (s *ScheduledTestRunnerService) reserveProbeWorkers(limit, requested int) int {
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	count := max(0, min(requested, limit-s.probeActive))
	s.probeActive += count
	return count
}

func (s *ScheduledTestRunnerService) runProbeTick() {
	repo, ok := s.planRepo.(ProbeRepository)
	if !ok || s.scheduledSvc == nil || s.scheduledSvc.settings == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cfg, err := s.scheduledSvc.GetProbeMonitor(ctx)
	if err != nil || !cfg.Enabled {
		return
	}
	now := time.Now()
	plans, err := repo.ListProbePlans(ctx, &now, cfg.MaxConcurrency)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "list probes: %v", err)
		return
	}
	count := s.reserveProbeWorkers(cfg.MaxConcurrency, len(plans))
	done := make(chan struct{}, count)
	for _, plan := range plans[:count] {
		go func() {
			defer func() {
				s.probeMu.Lock()
				s.probeActive--
				s.probeMu.Unlock()
				done <- struct{}{}
				if recover() != nil {
					logger.LegacyPrintf("service.scheduled_test_runner", "probe plan=%d panicked", plan.ID)
				}
			}()
			if err := s.runProbe(plan, repo, cfg); err != nil {
				logger.LegacyPrintf("service.scheduled_test_runner", "probe plan=%d: %v", plan.ID, err)
			}
		}()
	}
	for range count {
		<-done
	}
}

func (s *ScheduledTestRunnerService) runProbe(plan *ScheduledTestPlan, repo ProbeRepository, cfg *ProbeMonitorConfig) error {
	if plan.PelicanConfig == nil || !plan.PelicanConfig.ProbeMonitor || plan.PelicanConfig.Caliber != ProbeDirectSerial || plan.PelicanConfig.Quality != nil || plan.ModelID != cfg.ModelID {
		return nil
	}
	now := time.Now()
	until := now.Add(15 * time.Minute).Truncate(time.Microsecond)
	plan.ProbeSettings = cfg
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	claimed, err := s.planRepo.ClaimPelican(ctx, plan, now, until, now.Add(time.Duration(cfg.IntervalSeconds)*time.Second))
	if err != nil || !claimed {
		return err
	}
	defer func() {
		finish, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := s.planRepo.FinishPelican(finish, plan.ID, until, time.Now()); err != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "finish probe %d: %v", plan.ID, err)
		}
	}()
	if plan.ManualQualityRun {
		return s.runDeepProbe(ctx, repo, plan)
	}
	sampleCtx, stop := context.WithTimeout(ctx, 120*time.Second)
	defer stop()
	result := s.runPelicanSample(sampleCtx, plan)
	if result.QualityJudgment == nil {
		result.QualityJudgment = &QualityJudgment{Kind: plan.PelicanConfig.QuestionKind, Verdict: "unknown", Reason: "incomplete"}
	}
	states, err := repo.ListProbeStates(ctx, plan.ID)
	if err != nil {
		return err
	}
	if len(states) != 1 {
		return fmt.Errorf("missing probe state")
	}
	results, err := s.scheduledSvc.resultRepo.ListByPlanID(ctx, plan.ID, cfg.MaxResults, false)
	if err != nil {
		return err
	}
	scoreProbe(&states[0], append([]*ScheduledTestResult{result}, results...), cfg.WindowSamples, time.Now())
	result.PelicanConfig.ProbeScore = &states[0].Score
	saved, saveErr := s.scheduledSvc.saveResult(ctx, plan.ID, cfg.MaxResults, result)
	if !saved {
		return saveErr
	}
	if err := repo.SaveProbeState(ctx, &states[0]); err != nil {
		return err
	}
	return saveErr
}

func (s *ScheduledTestRunnerService) runDeepProbe(ctx context.Context, repo ProbeRepository, plan *ScheduledTestPlan) error {
	samples, err := newQualityRandomSamples(&PelicanTestConfig{ProbeMonitor: true, Caliber: ProbeDirectSerial, TriggerSource: "manual", TestChannel: "account", QuestionKind: QualityRandomQuestionKind, ParallelCount: 20, ReasoningEffort: "high", Quality: &QualityPolicy{Action: QualityActionObserveOnly}})
	if err != nil {
		return err
	}
	correct, valid := 0, 0
	for _, sample := range samples {
		if ctx.Err() != nil {
			break
		}
		samplePlan := *plan
		samplePlan.PelicanConfig = sample
		result := s.runPelicanSample(ctx, &samplePlan)
		if judgment := result.QualityJudgment; judgment != nil && judgment.Verdict != "unknown" {
			valid++
			if judgment.Verdict == "correct" {
				correct++
			}
		}
	}
	conclusion := ProbeDeepResult{ProbePoint: ProbePoint{At: time.Now()}, Reason: "manual", Verdict: "unknown"}
	if valid > 0 {
		conclusion.Score = 100 * float64(correct) / float64(valid)
	}
	if valid == len(samples) {
		conclusion.Verdict = probeGrade(conclusion.Score)
	}
	save, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	return repo.SaveProbeDeep(save, plan.ID, conclusion)
}

func judgeDeepProbe(expected, answer string) *QualityJudgment {
	judgment := &QualityJudgment{Kind: QualityRandomQuestionKind, RulesVersion: "reference-json-v1", Verdict: "incorrect", Reason: "reference_json"}
	var reference, actual any
	if json.Unmarshal([]byte(expected), &reference) == nil && json.Unmarshal([]byte(answer), &actual) == nil && reflect.DeepEqual(reference, actual) {
		judgment.Verdict = "correct"
	}
	return judgment
}
