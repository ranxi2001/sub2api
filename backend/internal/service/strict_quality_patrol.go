package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// SettingKeyStrictQualityPatrol stores the single strict quality patrol
// configuration (smart ops → account quality page).
const SettingKeyStrictQualityPatrol = "smart_ops_strict_quality_patrol"

// StrictQualityPatrolConfig is the centralized patrol configuration: one
// group allowlist plus one shared threshold set. It deliberately has no
// per-account options and no action choice — patrol plans always remove a
// failing account from the patrolled group only (remove_groups), because an
// account may serve several groups and disabling its scheduling would break
// the others.
type StrictQualityPatrolConfig struct {
	Enabled            bool    `json:"enabled"`
	GroupIDs           []int64 `json:"group_ids"`
	ModelID            string  `json:"model_id"`
	ReasoningEffort    string  `json:"reasoning_effort"`
	ParallelCount      int     `json:"parallel_count"`
	MinCorrect         int     `json:"min_correct"`
	MinReasoningTokens int     `json:"min_reasoning_tokens"`
	// ConfirmRounds is the number of consecutive failed rounds required
	// before an account is removed from its group. Single-round scores flip
	// too easily (the same account can score 8/8 then 5/8 ten minutes
	// apart), so removal defaults to 2 consecutive failed rounds.
	ConfirmRounds  int       `json:"confirm_rounds"`
	CronExpression string    `json:"cron_expression"`
	MaxResults     int       `json:"max_results"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func DefaultStrictQualityPatrolConfig() StrictQualityPatrolConfig {
	return StrictQualityPatrolConfig{
		GroupIDs:        []int64{},
		ReasoningEffort: "low",
		ParallelCount:   8,
		MinCorrect:      7,
		ConfirmRounds:   2,
		CronExpression:  "*/30 * * * *",
		MaxResults:      50,
	}
}

var strictPatrolEfforts = map[string]bool{
	"": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true,
}

// normalizeStrictQualityPatrolConfig canonicalizes the config in place and
// validates it. Disabled configs are checked leniently (shape only) so an
// admin can save a draft; enabling requires the full threshold set.
func normalizeStrictQualityPatrolConfig(cfg *StrictQualityPatrolConfig) error {
	cfg.ModelID = strings.TrimSpace(cfg.ModelID)
	cfg.ReasoningEffort = strings.TrimSpace(cfg.ReasoningEffort)
	cfg.CronExpression = strings.TrimSpace(cfg.CronExpression)
	seen := make(map[int64]bool, len(cfg.GroupIDs))
	groups := make([]int64, 0, len(cfg.GroupIDs))
	for _, id := range cfg.GroupIDs {
		if id <= 0 {
			return fmt.Errorf("invalid patrol group ID")
		}
		if !seen[id] {
			seen[id] = true
			groups = append(groups, id)
		}
	}
	if len(groups) > 100 {
		return fmt.Errorf("select at most 100 patrol groups")
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i] < groups[j] })
	cfg.GroupIDs = groups
	if cfg.ParallelCount < 0 || cfg.ParallelCount > 64 || cfg.MinCorrect < 0 || cfg.MinCorrect > 1000 ||
		cfg.MinReasoningTokens < 0 || cfg.MinReasoningTokens > 100000000 || cfg.MaxResults < 0 || cfg.MaxResults > 200 ||
		cfg.ConfirmRounds < 0 || cfg.ConfirmRounds > 10 {
		return fmt.Errorf("strict patrol thresholds out of range")
	}
	if !cfg.Enabled {
		return nil
	}
	if len(cfg.GroupIDs) == 0 {
		return fmt.Errorf("select at least one group for the strict quality patrol")
	}
	if cfg.ModelID == "" || len(cfg.ModelID) > 100 {
		return fmt.Errorf("patrol model must be 1-100 bytes")
	}
	if !strictPatrolEfforts[cfg.ReasoningEffort] {
		return fmt.Errorf("unsupported reasoning effort")
	}
	if cfg.ParallelCount < 1 {
		return fmt.Errorf("sample count must be at least 1")
	}
	if cfg.MinCorrect < 1 || cfg.MinCorrect > cfg.ParallelCount {
		return fmt.Errorf("minimum correct answers must be 1..sample count")
	}
	if cfg.ConfirmRounds == 0 {
		cfg.ConfirmRounds = 2
	}
	if cfg.MaxResults == 0 {
		cfg.MaxResults = 50
	}
	if cfg.MaxResults < cfg.ParallelCount {
		return fmt.Errorf("retained results must hold a full round of samples")
	}
	if _, err := computeNextRun(cfg.CronExpression, time.Now()); err != nil {
		return fmt.Errorf("invalid patrol schedule: %w", err)
	}
	return nil
}

func (s *ScheduledTestService) loadStrictQualityPatrol(ctx context.Context) (*StrictQualityPatrolConfig, error) {
	cfg := DefaultStrictQualityPatrolConfig()
	if s == nil || s.settings == nil {
		return &cfg, nil
	}
	raw, err := s.settings.GetValue(ctx, SettingKeyStrictQualityPatrol)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return &cfg, nil
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, fmt.Errorf("invalid strict quality patrol configuration: %w", err)
	}
	if cfg.GroupIDs == nil {
		cfg.GroupIDs = []int64{}
	}
	return &cfg, nil
}

// GetStrictQualityPatrol returns the saved patrol configuration (defaults
// when never saved).
func (s *ScheduledTestService) GetStrictQualityPatrol(ctx context.Context) (*StrictQualityPatrolConfig, error) {
	if _, observer := ObserverGroupIDs(ctx); observer {
		return nil, ErrObserverScope
	}
	cfg, err := s.loadStrictQualityPatrol(ctx)
	if errors.Is(err, ErrSettingNotFound) {
		defaults := DefaultStrictQualityPatrolConfig()
		return &defaults, nil
	}
	return cfg, err
}

// UpdateStrictQualityPatrol validates and saves the configuration, then
// expands it into per-account plans immediately (the runner keeps syncing
// every minute afterwards).
func (s *ScheduledTestService) UpdateStrictQualityPatrol(ctx context.Context, cfg *StrictQualityPatrolConfig) (*StrictQualityPatrolConfig, error) {
	if _, observer := ObserverGroupIDs(ctx); observer {
		return nil, ErrObserverScope
	}
	if s == nil || s.settings == nil {
		return nil, errQualityTemplatesUnavailable
	}
	if cfg == nil {
		return nil, fmt.Errorf("patrol configuration is required")
	}
	next := *cfg
	if err := normalizeStrictQualityPatrolConfig(&next); err != nil {
		return nil, err
	}
	next.UpdatedAt = time.Now()
	raw, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if err := s.settings.Set(ctx, SettingKeyStrictQualityPatrol, string(raw)); err != nil {
		return nil, err
	}
	if err := s.SyncStrictQualityPatrol(ctx); err != nil {
		// The configuration is saved; the runner retries the sync every minute.
		logger.LegacyPrintf("service.scheduled_test", "strict quality patrol sync after save: %v", err)
	}
	return &next, nil
}

// strictPatrolPlan builds the one plan shape the patrol ever creates. The
// action is fixed: remove_groups for the patrolled group only, with
// auto-restore. It never disables scheduling — an account may serve other
// groups that this patrol knows nothing about.
func strictPatrolPlan(cfg *StrictQualityPatrolConfig, groupID, accountID int64) *ScheduledTestPlan {
	return &ScheduledTestPlan{
		AccountID:      accountID,
		ModelID:        cfg.ModelID,
		CronExpression: cfg.CronExpression,
		Enabled:        true,
		MaxResults:     cfg.MaxResults,
		PelicanConfig: &PelicanTestConfig{
			RuleName:            "严格降智巡检",
			Prompt:              CandyPrompt,
			QuestionKind:        "candy",
			ReasoningEffort:     cfg.ReasoningEffort,
			ParallelCount:       cfg.ParallelCount,
			StrictPatrolGroupID: groupID,
			Quality: &QualityPolicy{
				ExpectedAnswer:     "21",
				Action:             "remove_groups",
				RemoveGroupIDs:     []int64{groupID},
				AutoRestore:        true,
				MinCorrect:         cfg.MinCorrect,
				MinReasoningTokens: cfg.MinReasoningTokens,
				ConfirmRounds:      cfg.ConfirmRounds,
			},
		},
	}
}

// strictPatrolPlanMatches compares the patrol-owned fields of a stored plan
// against the plan the current configuration would build.
func strictPatrolPlanMatches(current, want *ScheduledTestPlan) bool {
	if current == nil || want == nil || current.ModelID != want.ModelID ||
		current.CronExpression != want.CronExpression || current.MaxResults != want.MaxResults {
		return false
	}
	a, b := current.PelicanConfig, want.PelicanConfig
	if a == nil || b == nil {
		return a == b
	}
	if a.QuestionKind != b.QuestionKind || a.Prompt != b.Prompt || a.ReasoningEffort != b.ReasoningEffort ||
		a.ParallelCount != b.ParallelCount || a.StrictPatrolGroupID != b.StrictPatrolGroupID {
		return false
	}
	qa, qb := a.Quality, b.Quality
	if qa == nil || qb == nil {
		return qa == qb
	}
	return qa.ExpectedAnswer == qb.ExpectedAnswer && qa.Action == qb.Action && qa.AutoRestore == qb.AutoRestore &&
		qa.MinCorrect == qb.MinCorrect && qa.MinReasoningTokens == qb.MinReasoningTokens && qa.ConfirmRounds == qb.ConfirmRounds &&
		len(qa.RemoveGroupIDs) == len(qb.RemoveGroupIDs) &&
		(len(qa.RemoveGroupIDs) == 0 || qa.RemoveGroupIDs[0] == qb.RemoveGroupIDs[0])
}

type strictPatrolKey struct {
	groupID   int64
	accountID int64
}

// SyncStrictQualityPatrol expands the centralized configuration into one
// plan per (selected group, member account) and retires plans whose account
// left the selection. Every account in a selected group is treated alike.
// A plan that currently owns a removal is kept (paused when the patrol is
// off) so a later passing round can still auto-restore the membership.
func (s *ScheduledTestService) SyncStrictQualityPatrol(ctx context.Context) error {
	if s == nil || s.settings == nil || s.planRepo == nil {
		return nil
	}
	cfg, err := s.loadStrictQualityPatrol(ctx)
	if errors.Is(err, ErrSettingNotFound) {
		// Only an explicit configuration should retire existing patrol plans.
		return nil
	}
	if err != nil {
		return err
	}
	plans, err := s.planRepo.ListQualityPlans(ctx)
	if err != nil {
		return err
	}
	strictPlans := make(map[strictPatrolKey]*ScheduledTestPlan)
	accountHasQualityPlan := make(map[int64]bool)
	for _, plan := range plans {
		if plan == nil {
			continue
		}
		accountHasQualityPlan[plan.AccountID] = true
		if plan.PelicanConfig != nil && plan.PelicanConfig.StrictPatrolGroupID > 0 {
			strictPlans[strictPatrolKey{plan.PelicanConfig.StrictPatrolGroupID, plan.AccountID}] = plan
		}
	}
	desired := make(map[strictPatrolKey]bool)
	var firstErr error
	noteErr := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	if cfg.Enabled && s.templateRepo != nil {
		for _, groupID := range cfg.GroupIDs {
			accounts, err := s.templateRepo.MatchingAccounts(ctx, QualityRuleAccountFilter{Group: strconv.FormatInt(groupID, 10)})
			if err != nil {
				noteErr(err)
				continue
			}
			for _, account := range accounts {
				key := strictPatrolKey{groupID, account.ID}
				desired[key] = true
				want := strictPatrolPlan(cfg, groupID, account.ID)
				if current, ok := strictPlans[key]; ok {
					if current.Enabled && strictPatrolPlanMatches(current, want) {
						continue
					}
					current.ModelID = want.ModelID
					current.CronExpression = want.CronExpression
					current.MaxResults = want.MaxResults
					current.Enabled = true
					current.PelicanConfig = want.PelicanConfig
					next, err := nextPlanRun(current, time.Now())
					if err != nil {
						noteErr(err)
						continue
					}
					current.NextRunAt = &next
					if _, err := s.planRepo.Update(ctx, current); err != nil {
						noteErr(err)
					}
					continue
				}
				if accountHasQualityPlan[account.ID] {
					// One quality plan per account: never fight another rule
					// (or a patrol plan for a different group) over it.
					continue
				}
				supported, supportErr := s.filterQualityTemplatePlan(ctx, want)
				if supportErr != nil {
					noteErr(supportErr)
					continue
				}
				if !supported {
					continue
				}
				next, err := nextPlanRun(want, time.Now())
				if err != nil {
					noteErr(err)
					continue
				}
				want.NextRunAt = &next
				if _, err := s.planRepo.Create(ctx, want); err != nil {
					noteErr(err)
					continue
				}
				accountHasQualityPlan[account.ID] = true
			}
		}
	}
	for key, plan := range strictPlans {
		if desired[key] {
			continue
		}
		owned, err := s.qualityPlanOwnsMutation(ctx, plan.ID)
		if err != nil {
			noteErr(err)
			continue
		}
		if owned {
			if !cfg.Enabled && plan.Enabled {
				plan.Enabled = false
				if _, err := s.planRepo.Update(ctx, plan); err != nil {
					noteErr(err)
				}
			}
			continue
		}
		if err := s.planRepo.Delete(ctx, plan.ID); err != nil {
			noteErr(err)
		}
	}
	return firstErr
}

// qualityPlanOwnsMutation reports whether the plan currently owns an account
// mutation. Repositories without the capability report false.
func (s *ScheduledTestService) qualityPlanOwnsMutation(ctx context.Context, planID int64) (bool, error) {
	repo, ok := s.planRepo.(interface {
		HasQualityState(context.Context, int64) (bool, error)
	})
	if !ok {
		return false, nil
	}
	return repo.HasQualityState(ctx, planID)
}
