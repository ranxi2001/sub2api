package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

// A nil policy retains the original fallback contract, including old clients.
type OAuthPoolPolicy struct {
	ObserveOnly        bool    `json:"observe_only"`
	Scope              string  `json:"scope"`
	OAuthIDs           []int64 `json:"oauth_ids"`
	GroupIDs           []int64 `json:"group_ids"`
	CapacityEnabled    bool    `json:"capacity_enabled"`
	MetricEnabled      bool    `json:"metric_enabled"`
	CapacityMode       string  `json:"capacity_mode"`
	Combination        string  `json:"combination"`
	AvailableThreshold int     `json:"available_threshold"`
	MinimumSamples     int64   `json:"minimum_samples"`
	TriggerSeconds     int     `json:"trigger_seconds"`
	RecoveryAction     string  `json:"recovery_action"`
	RecoveryAvailable  int     `json:"recovery_available"`
	RecoverySeconds    int     `json:"recovery_seconds"`
	PauseMinutes       int     `json:"pause_minutes"`
	CooldownSeconds    int     `json:"cooldown_seconds"`
	Timezone           string  `json:"timezone"`
	CancelPending      bool    `json:"cancel_pending"`
}

func (p OAuthPoolPolicy) Validate() error {
	bad := errors.New("invalid OAuth pool scheduling policy")
	if !slices.Contains([]string{"all", "accounts", "groups"}, p.Scope) || !slices.Contains([]string{"available", "quota"}, p.CapacityMode) || !slices.Contains([]string{"any", "all"}, p.Combination) || !slices.Contains([]string{"keep", "disable", "pause"}, p.RecoveryAction) {
		return bad
	}
	if !p.CapacityEnabled && !p.MetricEnabled || p.AvailableThreshold < 0 || p.AvailableThreshold > 10000 || p.RecoveryAvailable <= p.AvailableThreshold || p.RecoveryAvailable > 10000 || p.MinimumSamples < 1 || p.MinimumSamples > 10000000 {
		return bad
	}
	for _, n := range []int{p.TriggerSeconds, p.RecoverySeconds, p.CooldownSeconds} {
		if n < 0 || n > 86400 {
			return bad
		}
	}
	if p.PauseMinutes < 1 || p.PauseMinutes > 43200 {
		return bad
	}
	if p.Timezone == "Local" {
		return bad
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return bad
	}
	for _, ids := range [][]int64{p.OAuthIDs, p.GroupIDs} {
		seen := map[int64]bool{}
		if len(ids) > 1000 {
			return bad
		}
		for _, id := range ids {
			if id <= 0 || seen[id] {
				return bad
			}
			seen[id] = true
		}
	}
	if p.Scope == "accounts" && len(p.OAuthIDs) == 0 || p.Scope == "groups" && len(p.GroupIDs) == 0 {
		return bad
	}
	return nil
}
func (p OAuthPoolPolicy) Includes(a *Account) bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeOAuth || a.IsShadow() {
		return false
	}
	switch p.Scope {
	case "accounts":
		return slices.Contains(p.OAuthIDs, a.ID)
	case "groups":
		for _, id := range a.GroupIDs {
			if slices.Contains(p.GroupIDs, id) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

type OAuthPoolObservation struct {
	QuotaSamples      int        `json:"quota_samples"`
	OldestObservation *time.Time `json:"oldest_observation,omitempty"`
	ScopeKey          string     `json:"scope_key"`
	At                time.Time  `json:"at"`
	Total             int        `json:"total"`
	Available         int        `json:"available"`
	Exhausted         int        `json:"exhausted"`
	Unknown           int        `json:"unknown"`
	Blocked           int        `json:"blocked"`
	MeanRemaining     float64    `json:"mean_remaining"`
	MedianRemaining   float64    `json:"median_remaining"`
	NextReset         *time.Time `json:"next_reset,omitempty"`
	InventoryOK       bool       `json:"inventory_ok"`
	Metric            *float64   `json:"metric,omitempty"`
	Samples           int64      `json:"samples"`
	MetricAt          *time.Time `json:"metric_at,omitempty"`
}
type OAuthPoolEvent struct {
	At        time.Time `json:"at"`
	AccountID int64     `json:"account_id"`
	Action    string    `json:"action"`
	Result    string    `json:"result"`
}
type OAuthPoolState struct {
	PolicyKey     string               `json:"policy_key"`
	Revision      string               `json:"revision"`
	Phase         string               `json:"phase"`
	Observation   OAuthPoolObservation `json:"observation"`
	Since         *time.Time           `json:"since,omitempty"`
	LastAction    *time.Time           `json:"last_action,omitempty"`
	Active        bool                 `json:"active"`
	RecoveryReady bool                 `json:"recovery_ready"`
	Handled       map[int64]bool       `json:"handled"`
	Owned         map[int64]time.Time  `json:"owned"`
	History       []OAuthPoolEvent     `json:"history"`
}
type OAuthPoolAction struct {
	AccountID int64
	Action    string
	Expected  time.Time
}
type OAuthPoolRepository interface {
	RunOAuthPoolCycle(context.Context, OAuthAutoConfig, func(*OAuthPoolState) []OAuthPoolAction) (*OAuthPoolState, error)
	LoadOAuthPoolState(context.Context) (*OAuthPoolState, error)
}
type oauthPoolMetricReader interface {
	GetOAuthPoolMetric(context.Context, string, time.Time, time.Time, []int64) (*OpenAIAPIKeyFallbackObservation, error)
}

// Unknown is not false: ALL needs every condition known, ANY needs one true.
func oauthPoolConditions(p OAuthPoolPolicy, c OpenAIAPIKeyFallbackConfig, o OAuthPoolObservation) (trigger, recovered, known bool) {
	count, valid, hit := 0, 0, 0
	if p.CapacityEnabled {
		count++
		if o.InventoryOK && o.Total > 0 {
			if p.CapacityMode != "quota" || o.Unknown == 0 {
				valid++
				if p.CapacityMode == "quota" {
					if o.Total-o.Exhausted <= p.AvailableThreshold {
						hit++
					}
				} else if o.Available <= p.AvailableThreshold {
					hit++
				}
			}
		}
	}
	if p.MetricEnabled {
		count++
		if o.Metric != nil && o.Samples >= p.MinimumSamples {
			valid++
			if *o.Metric < c.Threshold {
				hit++
			}
		}
	}
	known = valid == count
	trigger = hit > 0
	if p.Combination == "all" {
		trigger = known && hit == count
	}
	recovered = known && hit == 0 && o.InventoryOK && o.Total > 0 && o.Available >= p.RecoveryAvailable
	return
}

func planOAuthPoolCycle(state *OAuthPoolState, cfg OAuthAutoConfig, o OAuthPoolObservation, targets []*Account) []OAuthPoolAction {
	p := cfg.OpenAIAPIKeyFallback.PoolPolicy
	if !state.Observation.At.IsZero() && !o.At.After(state.Observation.At) {
		return nil
	}
	policyBytes, _ := json.Marshal(cfg.OpenAIAPIKeyFallback)
	policyKey := fmt.Sprintf("%x", sha256.Sum256(policyBytes))
	if state.PolicyKey != policyKey {
		state.PolicyKey = policyKey
		state.Since = nil
		state.Handled = map[int64]bool{}
		state.Active = false
	}
	if o.At.Sub(state.Observation.At) > 45*time.Second {
		state.Since = nil
	}
	state.Revision = cfg.Revision
	if state.Owned == nil {
		state.Owned = map[int64]time.Time{}
	}
	if state.Handled == nil {
		state.Handled = map[int64]bool{}
	}
	for id := range state.Owned {
		if !slices.Contains(cfg.OpenAIAPIKeyFallback.AccountIDs, id) {
			delete(state.Owned, id)
		}
	}
	for id := range state.Handled {
		if !slices.Contains(cfg.OpenAIAPIKeyFallback.AccountIDs, id) {
			delete(state.Handled, id)
		}
	}
	state.Observation = o
	// Queued closes need a current, continuously stable recovery observation.
	// Never carry execution permission through unknown or hysteresis samples.
	state.RecoveryReady = false
	if !cfg.OpenAIAPIKeyFallback.Enabled {
		state.Phase = "disabled"
		state.Since = nil
		return nil
	}
	trigger, recovered, known := oauthPoolConditions(*p, cfg.OpenAIAPIKeyFallback, o)
	phase := "watching"
	delay := p.TriggerSeconds
	if trigger {
		phase = "waiting_trigger"
		if state.Active {
			phase = "fallback_active"
			delay = 0
		}
	} else if recovered && (state.Active || p.RecoveryAction != "keep" && state.LastAction != nil) {
		phase = "waiting_recovery"
		delay = p.RecoverySeconds
	} else if !known || !o.InventoryOK || o.Total == 0 {
		phase = "unknown"
	}
	if phase != "waiting_trigger" && phase != "waiting_recovery" && phase != "fallback_active" {
		state.Since = nil
		state.Phase = phase
		return nil
	}
	if state.Phase != phase || state.Since == nil {
		at := o.At
		state.Since = &at
	}
	state.Phase = phase
	if o.At.Sub(*state.Since) < time.Duration(delay)*time.Second {
		return nil
	}
	if p.ObserveOnly {
		return nil
	}
	state.RecoveryReady = recovered
	if state.LastAction != nil && o.At.Sub(*state.LastAction) < time.Duration(p.CooldownSeconds)*time.Second {
		return nil
	}
	// After recovery was scheduled, only refresh its execution permission.
	// Rebuilding stability must not schedule another disposition or take ownership.
	if !trigger && !state.Active {
		return nil
	}
	actions := []OAuthPoolAction{}
	if trigger {
		state.Phase = "fallback_active"
		if !state.Active {
			state.Active = true
			state.Handled = map[int64]bool{}
		}
		for _, a := range targets {
			if a == nil || !slices.Contains(cfg.OpenAIAPIKeyFallback.AccountIDs, a.ID) || state.Handled[a.ID] {
				continue
			}
			if !validOpenAIAPIKeyFallbackAccount(a) {
				continue
			}
			// Already open accounts remain outside automatic recovery ownership.
			if a.Schedulable {
				state.Handled[a.ID] = true
				continue
			}
			actions = append(actions, OAuthPoolAction{AccountID: a.ID, Action: "open", Expected: a.UpdatedAt})
		}
	} else {
		for _, a := range targets {
			if a == nil || !slices.Contains(cfg.OpenAIAPIKeyFallback.AccountIDs, a.ID) {
				continue
			}
			stamp, owned := state.Owned[a.ID]
			if !owned {
				continue
			}
			if p.RecoveryAction != "keep" {
				actions = append(actions, OAuthPoolAction{AccountID: a.ID, Action: p.RecoveryAction, Expected: stamp})
			}
		}
		state.Active = false
		state.Handled = map[int64]bool{}
	}
	return actions
}

func (s *AccountOpsService) evaluateOAuthPool(ctx context.Context, cfg OAuthAutoConfig) {
	repo, ok := s.accounts.(OAuthPoolRepository)
	if !ok {
		s.fallbackStatus.Store(OpenAIAPIKeyFallbackStatus{LastErrorCategory: "accounts_unavailable"})
		return
	}
	p := cfg.OpenAIAPIKeyFallback.PoolPolicy
	if !cfg.OpenAIAPIKeyFallback.Enabled {
		state, err := repo.RunOAuthPoolCycle(ctx, cfg, func(state *OAuthPoolState) []OAuthPoolAction {
			state.Phase = "disabled"
			state.Active = false
			state.RecoveryReady = false
			state.Since = nil
			state.Revision = cfg.Revision
			state.PolicyKey = ""
			return nil
		})
		if err == nil {
			s.fallbackStatus.Store(OpenAIAPIKeyFallbackStatus{Pool: state})
		}
		return
	}
	o := OAuthPoolObservation{At: time.Now().UTC()}
	accounts, err := s.accounts.ListAllWithFilters(ctx, PlatformOpenAI, AccountTypeOAuth, "", "", 0, "")
	o.InventoryOK = err == nil
	dependency, _ := s.fallbackSLAReader.Load().(openAIAPIKeyFallbackReader)
	ids := []int64{}
	capacity := []opsOAuthCapacityAccount{}
	if o.InventoryOK {
		for i := range accounts {
			a := &accounts[i]
			if !p.Includes(a) {
				continue
			}
			o.Total++
			ids = append(ids, a.ID)
			if a.Concurrency > 0 && openAIAPIKeyFallbackOAuthAvailable(ctx, a, dependency.settings, o.At) {
				o.Available++
			}
			item := s.oauthCapacityAccount(ctx, a, &AccountOpsEvent{}, o.At)
			if !openAICodexSnapshotIdentityTrusted(a) {
				item.Remaining = nil
				item.Available = false
			}
			capacity = append(capacity, item)
			// A fresh trusted 5h OR 7d exhaustion proves quota exhaustion. Missing evidence does not.
			exhausted := false
			known := item.Remaining != nil && openAICodexSnapshotIdentityTrusted(a)
			if known && *item.Remaining == 0 {
				exhausted = true
			}
			if openAICodexSnapshotIdentityTrusted(a) {
				// A partial 7d update must not refresh the retained 5h sample or
				// move its relative reset. Use each field's original observation.
				extra := qualityQuotaWindowObservation(a.Extra, "5h", o.At)
				observed := codexUpdatesTime(extra)
				if used, valid := resolveOpenAIQuotaUtilization(extra, "5h", o.At); valid && !observed.IsZero() && o.At.Sub(observed) >= 0 && o.At.Sub(observed) <= opsOAuthCapacityFreshness && !math.IsNaN(used) && !math.IsInf(used, 0) && used >= 1 {
					exhausted = true
					known = true
				}
			}
			if exhausted {
				o.Exhausted++
			} else if !known {
				o.Unknown++
			}
		}
	}
	stats := summarizeOAuthCapacity(capacity, o.At)
	o.QuotaSamples = stats.Total - stats.Unknown
	o.OldestObservation = stats.Oldest
	o.Blocked = stats.Blocked
	o.MeanRemaining = stats.Mean
	o.MedianRemaining = stats.Median
	o.NextReset = stats.NextReset
	slices.Sort(ids)
	scopeJSON, _ := json.Marshal(ids)
	o.ScopeKey = fmt.Sprintf("%x", sha256.Sum256(scopeJSON))
	cached, _ := repo.LoadOAuthPoolState(ctx)
	if cached != nil && cached.Revision == cfg.Revision && cached.Observation.ScopeKey == o.ScopeKey && cached.Observation.MetricAt != nil && o.At.Sub(*cached.Observation.MetricAt) >= 0 && o.At.Sub(*cached.Observation.MetricAt) < time.Minute {
		o.Metric = cached.Observation.Metric
		o.MetricAt = cached.Observation.MetricAt
		o.Samples = cached.Observation.Samples
	}
	if p.MetricEnabled && o.InventoryOK && o.Total > 0 && o.MetricAt == nil {
		if reader, ok := dependency.reader.(oauthPoolMetricReader); ok {
			observation, err := reader.GetOAuthPoolMetric(ctx, cfg.OpenAIAPIKeyFallback.Metric, o.At.Add(-time.Duration(cfg.OpenAIAPIKeyFallback.WindowMinutes)*time.Minute), o.At, ids)
			if err == nil && observation != nil && observation.Samples > 0 && !math.IsNaN(observation.Value) && !math.IsInf(observation.Value, 0) && observation.Value >= 0 && observation.Value <= 100 {
				o.Metric = &observation.Value
				o.Samples = observation.Samples
				o.MetricAt = &o.At
			}
		}
	}
	targets, err := s.accounts.GetByIDs(ctx, cfg.OpenAIAPIKeyFallback.AccountIDs)
	if err != nil {
		s.fallbackStatus.Store(OpenAIAPIKeyFallbackStatus{LastErrorCategory: "accounts_unavailable"})
		return
	}
	state, err := repo.RunOAuthPoolCycle(ctx, cfg, func(state *OAuthPoolState) []OAuthPoolAction { return planOAuthPoolCycle(state, cfg, o, targets) })
	if err != nil {
		s.fallbackStatus.Store(OpenAIAPIKeyFallbackStatus{LastErrorCategory: "account_enable_failed"})
		return
	}
	s.fallbackStatus.Store(OpenAIAPIKeyFallbackStatus{LastCheckedAt: &o.At, OAuthAccountCount: o.Total, OAuthAvailableCount: o.Available, Metric: cfg.OpenAIAPIKeyFallback.Metric, MetricValue: o.Metric, Samples: o.Samples, WindowMinutes: cfg.OpenAIAPIKeyFallback.WindowMinutes, LastMetricCheckedAt: o.MetricAt, Pool: state})
}

func (s *AccountOpsService) OAuthPoolStatus(ctx context.Context) *OAuthPoolState {
	if repo, ok := s.accounts.(OAuthPoolRepository); ok {
		state, err := repo.LoadOAuthPoolState(ctx)
		if err == nil {
			return state
		}
	}
	return nil
}
