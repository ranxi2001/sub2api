package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"time"
)

const SettingKeyProbeMonitor = "smart_ops_account_probe_monitor"
const ProbeDirectSerial = "direct_serial"

type ProbeMonitorConfig struct {
	Enabled          bool    `json:"enabled"`
	GroupIDs         []int64 `json:"group_ids"`
	ModelID          string  `json:"model_id"`
	IntervalSeconds  int     `json:"interval_seconds"`
	WindowSamples    int     `json:"window_samples"`
	CialloEveryNRuns int     `json:"ciallo_every_n_runs"`
	MaxResults       int     `json:"max_results"`
	MaxConcurrency   int     `json:"max_concurrency"`
	DeepMode         string  `json:"deep_mode"`
}

func DefaultProbeMonitorConfig() ProbeMonitorConfig {
	return ProbeMonitorConfig{GroupIDs: []int64{}, ModelID: "gpt-6.3-astra", IntervalSeconds: 60, WindowSamples: 20, CialloEveryNRuns: 60, MaxResults: 200, MaxConcurrency: 4, DeepMode: "manual"}
}

func (cfg *ProbeMonitorConfig) normalize() error {
	cfg.ModelID = strings.TrimSpace(cfg.ModelID)
	if cfg.ModelID == "" || len(cfg.ModelID) > 100 || cfg.DeepMode != "manual" {
		return fmt.Errorf("a text model and manual deep mode are required")
	}
	if cfg.IntervalSeconds < 30 || cfg.IntervalSeconds > 600 || cfg.MaxConcurrency < 1 || cfg.MaxConcurrency > 64 || cfg.CialloEveryNRuns < 1 || cfg.CialloEveryNRuns > 100000 || cfg.WindowSamples < 1 || cfg.MaxResults < cfg.WindowSamples || cfg.MaxResults > 1000 {
		return fmt.Errorf("invalid probe interval, concurrency, cadence or retention window")
	}
	groups := make([]int64, 0, len(cfg.GroupIDs))
	seen := map[int64]bool{}
	for _, id := range cfg.GroupIDs {
		if id <= 0 {
			return fmt.Errorf("invalid group ID")
		}
		if !seen[id] {
			groups = append(groups, id)
			seen[id] = true
		}
	}
	cfg.GroupIDs = groups
	if cfg.Enabled && len(groups) == 0 {
		return fmt.Errorf("select at least one probe group")
	}
	return nil
}

type ProbePoint struct {
	At    time.Time `json:"at"`
	Score float64   `json:"score"`
}
type ProbeDeepResult struct {
	ProbePoint
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
}
type ProbeState struct {
	GroupNames      string            `json:"group_names"`
	ModelID         string            `json:"model_id"`
	AccountID       int64             `json:"account_id"`
	AccountName     string            `json:"account_name"`
	PlanID          int64             `json:"plan_id"`
	Caliber         string            `json:"caliber"`
	Score           float64           `json:"score"`
	Grade           string            `json:"grade"`
	DogRate         float64           `json:"dog_rate"`
	DogValidSamples int               `json:"dog_valid_samples"`
	CialloVerdict   string            `json:"ciallo_verdict"`
	CialloAt        *time.Time        `json:"ciallo_at"`
	AvgLatencyMS    float64           `json:"avg_latency_ms"`
	SuccessRate     float64           `json:"success_rate"`
	ScoreHistory    []ProbePoint      `json:"score_history"`
	DeepHistory     []ProbeDeepResult `json:"deep_history"`
	UpdatedAt       *time.Time        `json:"updated_at"`
	Busy            bool              `json:"busy"`
}

type ProbeRecord struct {
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	Verdict   string    `json:"verdict"`
	LatencyMS int64     `json:"latency_ms"`
	Excerpt   string    `json:"excerpt"`
	Score     *float64  `json:"score"`
	Caliber   string    `json:"caliber"`
}

func (s *ScheduledTestService) ProbeRecords(ctx context.Context, planID int64) ([]ProbeRecord, error) {
	if _, observer := ObserverGroupIDs(ctx); observer {
		return nil, ErrObserverScope
	}
	plan, err := s.planRepo.GetByID(ctx, planID)
	if err != nil || plan == nil || plan.PelicanConfig == nil || !plan.PelicanConfig.ProbeMonitor || plan.PelicanConfig.Caliber != ProbeDirectSerial {
		return nil, fmt.Errorf("unknown probe plan")
	}
	results, err := s.resultRepo.ListByPlanID(ctx, planID, plan.MaxResults, true)
	if err != nil {
		return nil, err
	}
	records := []ProbeRecord{}
	for _, result := range results {
		cfg := result.PelicanConfig
		if cfg == nil || !cfg.ProbeMonitor || cfg.Caliber != ProbeDirectSerial || (cfg.QuestionKind != QualityDogQuestionKind && cfg.QuestionKind != QualityCialloQuestionKind) {
			continue
		}
		verdict := "incomplete"
		if result.QualityJudgment != nil {
			verdict = result.QualityJudgment.Reason
		}
		excerpt := []rune(result.ResponseText)
		records = append(records, ProbeRecord{At: result.StartedAt, Kind: cfg.QuestionKind, Verdict: verdict, LatencyMS: result.LatencyMs, Excerpt: string(excerpt[:min(100, len(excerpt))]), Score: cfg.ProbeScore, Caliber: cfg.Caliber})
	}
	return records, nil
}

type ProbeRepository interface {
	ListProbePlans(context.Context, *time.Time, int) ([]*ScheduledTestPlan, error)
	ListProbeStates(context.Context, int64) ([]ProbeState, error)
	SaveProbeState(context.Context, *ProbeState) error
	SaveProbeDeep(context.Context, int64, ProbeDeepResult) error
	TriggerProbeDeep(context.Context, int64) error
}

func (s *ScheduledTestService) GetProbeMonitor(ctx context.Context) (*ProbeMonitorConfig, error) {
	if _, observer := ObserverGroupIDs(ctx); observer {
		return nil, ErrObserverScope
	}
	cfg := DefaultProbeMonitorConfig()
	if s.settings == nil {
		return &cfg, nil
	}
	raw, err := s.settings.GetValue(ctx, SettingKeyProbeMonitor)
	if errors.Is(err, ErrSettingNotFound) {
		return &cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, err
	}
	return &cfg, cfg.normalize()
}

func (s *ScheduledTestService) UpdateProbeMonitor(ctx context.Context, cfg ProbeMonitorConfig) error {
	if _, observer := ObserverGroupIDs(ctx); observer {
		return ErrObserverScope
	}
	if s.settings == nil {
		return errQualityTemplatesUnavailable
	}
	if err := cfg.normalize(); err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err = s.settings.Set(ctx, SettingKeyProbeMonitor, string(raw)); err != nil {
		return err
	}
	return s.SyncProbeMonitor(ctx)
}

func (s *ScheduledTestService) ProbeStates(ctx context.Context) ([]ProbeState, error) {
	if _, observer := ObserverGroupIDs(ctx); observer {
		return nil, ErrObserverScope
	}
	repo, ok := s.planRepo.(ProbeRepository)
	if !ok {
		return nil, errQualityTemplatesUnavailable
	}
	return repo.ListProbeStates(ctx, 0)
}

func (s *ScheduledTestService) TriggerProbeDeep(ctx context.Context, accountID int64) error {
	cfg, err := s.GetProbeMonitor(ctx)
	if err != nil {
		return err
	}
	repo, ok := s.planRepo.(ProbeRepository)
	if !ok || !cfg.Enabled || accountID <= 0 {
		return fmt.Errorf("probe monitor is not active")
	}
	return repo.TriggerProbeDeep(ctx, accountID)
}

func firstProbeRun(accountID int64, interval int, now time.Time) time.Time {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(strconv.FormatInt(accountID, 10)))
	offset := int64(hash.Sum32()) % int64(interval)
	return time.Unix(now.Unix()+1+(offset-now.Unix()%int64(interval)+int64(interval)-1)%int64(interval), 0)
}

func (s *ScheduledTestService) SyncProbeMonitor(ctx context.Context) error {
	if s == nil || s.settings == nil || s.templateRepo == nil {
		return nil
	}
	repo, ok := s.planRepo.(ProbeRepository)
	if !ok {
		return nil
	}
	cfg, err := s.GetProbeMonitor(ctx)
	if err != nil {
		return err
	}
	plans, err := repo.ListProbePlans(ctx, nil, 0)
	if err != nil {
		return err
	}
	desired := map[int64]bool{}
	if cfg.Enabled {
		for _, groupID := range cfg.GroupIDs {
			accounts, err := s.templateRepo.MatchingAccounts(ctx, QualityRuleAccountFilter{Group: strconv.FormatInt(groupID, 10)})
			if err != nil {
				return err
			}
			for _, account := range accounts {
				desired[account.ID] = true
			}
		}
	}
	existing := map[int64]*ScheduledTestPlan{}
	now := time.Now()
	for _, plan := range plans {
		existing[plan.AccountID] = plan
		if !desired[plan.AccountID] && (plan.RunningUntil == nil || plan.RunningUntil.Before(now)) {
			if err := s.planRepo.Delete(ctx, plan.ID); err != nil {
				return err
			}
		}
	}
	for id := range desired {
		schedule := fmt.Sprintf("@every %ds", cfg.IntervalSeconds)
		current := existing[id]
		if current != nil && current.Enabled && current.ModelID == cfg.ModelID && current.MaxResults == cfg.MaxResults && current.CronExpression == schedule {
			continue
		}
		next := firstProbeRun(id, cfg.IntervalSeconds, now)
		want := &ScheduledTestPlan{AccountID: id, ModelID: cfg.ModelID, Enabled: true, CronExpression: schedule, NextRunAt: &next, MaxResults: cfg.MaxResults, PelicanConfig: &PelicanTestConfig{RuleName: "账号探针监控", ProbeMonitor: true, Caliber: ProbeDirectSerial, QuestionKind: QualityDogQuestionKind, Prompt: dogPrompt, ParallelCount: 1, TestChannel: "account"}}
		if current == nil {
			_, err = s.planRepo.Create(ctx, want)
		} else {
			if current.ManualQualityRun || current.RunningUntil != nil && current.RunningUntil.After(now) {
				continue
			}
			want.ID = current.ID
			_, err = s.planRepo.Update(ctx, want)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func probeGrade(score float64) string {
	switch {
	case score >= 85:
		return "healthy"
	case score >= 70:
		return "attention"
	case score >= 50:
		return "suspected"
	default:
		return "degraded"
	}
}

func scoreProbe(state *ProbeState, results []*ScheduledTestResult, window int, now time.Time) {
	state.DogValidSamples, state.DogRate, state.SuccessRate, state.AvgLatencyMS = 0, 0, 0, 0
	total := 0
	for _, result := range results {
		cfg := result.PelicanConfig
		if cfg == nil || !cfg.ProbeMonitor || cfg.Caliber != ProbeDirectSerial || (cfg.QuestionKind != QualityDogQuestionKind && cfg.QuestionKind != QualityCialloQuestionKind) {
			continue
		}
		total++
		state.AvgLatencyMS += float64(result.LatencyMs)
		judgment := result.QualityJudgment
		if result.Status != "success" || judgment == nil || (judgment.Verdict != "correct" && judgment.Verdict != "incorrect") {
			continue
		}
		state.SuccessRate++
		if cfg.QuestionKind == QualityCialloQuestionKind {
			if state.CialloAt == nil || result.StartedAt.After(*state.CialloAt) {
				state.CialloAt = &result.StartedAt
				state.CialloVerdict = judgment.Reason
			}
			continue
		}
		state.DogValidSamples++
		if judgment.Verdict == "correct" {
			state.DogRate++
		}
		if state.DogValidSamples == window {
			break
		}
	}
	if total == 0 {
		return
	}
	state.AvgLatencyMS /= float64(total)
	state.SuccessRate /= float64(total)
	if state.DogValidSamples > 0 {
		state.DogRate /= float64(state.DogValidSamples)
	}
	latency := math.Min(1, math.Max(0, (10000-state.AvgLatencyMS)/7000))
	state.Score = 60*state.DogRate + 10*state.SuccessRate + 10*latency
	if state.CialloAt == nil {
		state.Score /= 0.8
	} else if state.CialloVerdict == "matched" {
		state.Score += 20
	}
	state.Grade = probeGrade(state.Score)
	state.UpdatedAt = &now
	hour := now.UTC().Truncate(time.Hour)
	history := state.ScoreHistory[:0]
	for _, point := range state.ScoreHistory {
		if point.At.After(hour.Add(-7*24*time.Hour)) && point.At.Before(hour) {
			history = append(history, point)
		}
	}
	state.ScoreHistory = append(history, ProbePoint{At: hour, Score: state.Score})
}
