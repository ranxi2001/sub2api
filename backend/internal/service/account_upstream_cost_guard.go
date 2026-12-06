package service

// Adapted from kiss-kedaya/sub2api@0a0fd0568d1d0f0f17deba3e605ea1e015b3b257
// account_upstream_rate_guard.go: custom threshold, freshness, independent hold,
// opt-in/auto-resume, and stale-snapshot fencing. Selling-price comparisons and
// account-rate/1.0 fallback are excluded: multipliers are not procurement prices.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	UpstreamCostGuardExtraKey      = "upstream_cost_guard"
	UpstreamCostGuardStateExtraKey = "upstream_cost_guard_state"
)

type UpstreamCostGuardConfig struct {
	Enabled           bool    `json:"enabled"`
	AutoResume        bool    `json:"auto_resume"`
	MaxRateMultiplier float64 `json:"max_rate_multiplier"`
	MaxAgeSeconds     int     `json:"max_age_seconds"`
	HysteresisPercent float64 `json:"hysteresis_percent"`
}
type UpstreamCostGuardVerdict struct {
	Status     string     `json:"status"`
	Reason     string     `json:"reason"`
	Source     string     `json:"source"`
	Rate       *float64   `json:"rate,omitempty"`
	ObservedAt *time.Time `json:"observed_at,omitempty"`
	CheckedAt  time.Time  `json:"checked_at"`
	// Held belongs only to this policy. It never changes accounts.schedulable.
	Held bool `json:"held"`
}
type UpstreamCostGuardView struct {
	Config     UpstreamCostGuardConfig   `json:"config"`
	Revision   time.Time                 `json:"revision"`
	Evaluation UpstreamCostGuardVerdict  `json:"evaluation"`
	State      *UpstreamCostGuardVerdict `json:"state,omitempty"`
}

func DefaultUpstreamCostGuardConfig() UpstreamCostGuardConfig {
	return UpstreamCostGuardConfig{AutoResume: true, MaxAgeSeconds: 900, HysteresisPercent: 5}
}
func validCostGuardRate(v float64) bool {
	return v > 0 && v <= 1000 && !math.IsNaN(v) && !math.IsInf(v, 0)
}
func ValidateUpstreamCostGuardConfig(c UpstreamCostGuardConfig) error {
	if c.MaxAgeSeconds < 60 || c.MaxAgeSeconds > 3600 || math.IsNaN(c.HysteresisPercent) || math.IsInf(c.HysteresisPercent, 0) || c.HysteresisPercent <= 0 || c.HysteresisPercent > 50 || (c.Enabled && !validCostGuardRate(c.MaxRateMultiplier)) {
		return infraerrors.BadRequest("COST_GUARD_INVALID", "max_rate_multiplier must be >0 and <=1000; quote age 60-3600 seconds; hysteresis >0 and <=50 percent")
	}
	return nil
}

// Recursively reject all server-owned observation/hold fields and unknown keys.
func DecodeUpstreamCostGuardConfig(raw []byte) (UpstreamCostGuardConfig, error) {
	c := DefaultUpstreamCostGuardConfig()
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return c, errors.New("configuration must be an object")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return c, errors.New("unexpected trailing configuration")
	}
	return c, ValidateUpstreamCostGuardConfig(c)
}
func costGuardConfigFromExtra(extra map[string]any) (UpstreamCostGuardConfig, error) {
	raw, exists := extra[UpstreamCostGuardExtraKey]
	if !exists {
		return DefaultUpstreamCostGuardConfig(), nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return UpstreamCostGuardConfig{}, err
	}
	return DecodeUpstreamCostGuardConfig(data)
}
func UpstreamCostGuardState(extra map[string]any) *UpstreamCostGuardVerdict {
	raw, ok := extra[UpstreamCostGuardStateExtraKey]
	if !ok {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var v UpstreamCostGuardVerdict
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	return &v
}
func HasUpstreamCostGuardHold(extra map[string]any) bool {
	// Scheduler projection stores ordinary JSON maps; avoid decoding on admission.
	if m, ok := extra[UpstreamCostGuardStateExtraKey].(map[string]any); ok {
		held, _ := m["held"].(bool)
		return held
	}
	if v, ok := extra[UpstreamCostGuardStateExtraKey].(UpstreamCostGuardVerdict); ok {
		return v.Held
	}
	return false
}

// Only the same account's persisted, sanitized Sub2API token-scope v1 quote
// can be compared with an explicit ceiling for that very field. Identity edits
// clear the snapshot under the account row lock; apply also fences updated_at.
func EvaluateUpstreamCostGuard(a *Account, now time.Time) UpstreamCostGuardVerdict {
	v := UpstreamCostGuardVerdict{Status: "inconclusive", Reason: "missing_quote", Source: "sub2api.effective_rate_multiplier", CheckedAt: now, Held: HasUpstreamCostGuardHold(a.Extra)}
	c, err := costGuardConfigFromExtra(a.Extra)
	if err != nil {
		v.Reason = "invalid_config"
		return v
	}
	if !c.Enabled {
		v.Status = "disabled"
		v.Reason = "disabled"
		v.Held = false
		return v
	}
	if !IsUpstreamBillingProbeIdentity(a.Platform, a.Type) {
		v.Reason = "unsupported_account"
		return v
	}
	if enabled, ok := a.Extra[UpstreamBillingProbeEnabledExtraKey].(bool); !ok || !enabled {
		v.Reason = "probe_disabled"
		return v
	}
	if provider, ok := a.Extra[UpstreamBillingProviderExtraKey]; ok && provider != "sub2api" && provider != "" {
		v.Reason = "unknown_provider"
		return v
	}
	s := decodeUpstreamBillingProbeSnapshot(a.Extra)
	if s == nil {
		return v
	}
	v.ObservedAt = s.ReceivedAt
	// Do not accept cached success attached to a failed attempt or invent expiry.
	if s.Status != UpstreamBillingProbeStatusOK {
		v.Reason = "probe_failed"
		return v
	}
	if s.ReceivedAt == nil || s.FreshUntil == nil || s.ReceivedAt.IsZero() || now.Before(*s.ReceivedAt) || !s.FreshUntil.After(*s.ReceivedAt) || !now.Before(*s.FreshUntil) || now.Sub(*s.ReceivedAt) >= time.Duration(c.MaxAgeSeconds)*time.Second {
		v.Reason = "stale_quote"
		return v
	}
	// A recently received cached response is not a fresh upstream observation.
	observedText, _ := s.Data["observed_at"].(string)
	observed, observedErr := time.Parse(time.RFC3339Nano, observedText)
	if observedErr != nil || observed.IsZero() || now.Before(observed) || now.Sub(observed) >= time.Duration(c.MaxAgeSeconds)*time.Second {
		v.Reason = "stale_quote"
		return v
	}
	version, ok := resolveAccountExtraNumber(s.Data, "schema_version")
	if !ok || version != 1 || s.Data["cost_guard_scope_verified"] != true || s.Data["object"] != "sub2api.key_billing" || s.Data["billing_scope"] != "token" || s.Data["billing_mode"] == "multi_group" {
		v.Reason = "scope_unknown"
		return v
	}
	rate, ok := upstreamBillingRateAt(s.Data, now)
	if !ok || rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		v.Reason = "unknown_rate"
		return v
	}
	v.Rate = &rate
	if profitControlOverThreshold(rate, c.MaxRateMultiplier) {
		v.Status = "blocked"
		v.Reason = "exceeded_threshold"
		v.Held = true
		return v
	}
	if v.Held && (!c.AutoResume || profitControlOverThreshold(rate, c.MaxRateMultiplier*(1-c.HysteresisPercent/100))) {
		v.Status = "blocked"
		v.Reason = "awaiting_recovery"
		return v
	}
	v.Status = "clear"
	v.Reason = "within_threshold"
	v.Held = false
	return v
}
func BuildUpstreamCostGuardView(a *Account, now time.Time) UpstreamCostGuardView {
	c, _ := costGuardConfigFromExtra(a.Extra)
	return UpstreamCostGuardView{Config: c, Revision: a.UpdatedAt, Evaluation: EvaluateUpstreamCostGuard(a, now), State: UpstreamCostGuardState(a.Extra)}
}

type upstreamCostGuardRepository interface {
	SaveUpstreamCostGuard(context.Context, int64, UpstreamCostGuardConfig, time.Time) (bool, error)
	ApplyUpstreamCostGuard(context.Context, int64, UpstreamCostGuardVerdict, time.Time) (bool, error)
	ListUpstreamCostGuardAccounts(context.Context, int64, int) ([]Account, error)
}

func (s *UpstreamBillingProbeService) GetCostGuard(ctx context.Context, id int64) (*UpstreamCostGuardView, error) {
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	view := BuildUpstreamCostGuardView(a, s.currentTime())
	return &view, nil
}
func (s *UpstreamBillingProbeService) SaveCostGuard(ctx context.Context, id int64, c UpstreamCostGuardConfig, revision time.Time) (*UpstreamCostGuardView, error) {
	if err := ValidateUpstreamCostGuardConfig(c); err != nil {
		return nil, err
	}
	if revision.IsZero() {
		return nil, infraerrors.BadRequest("COST_GUARD_REVISION_REQUIRED", "reload the account before saving")
	}
	repo, ok := s.accountRepo.(upstreamCostGuardRepository)
	if !ok {
		return nil, ErrUpstreamBillingProbeUnavailable
	}
	changed, err := repo.SaveUpstreamCostGuard(ctx, id, c, revision)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, infraerrors.Conflict("COST_GUARD_STALE", "account changed; reload before saving")
	}
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err = repo.ApplyUpstreamCostGuard(ctx, id, EvaluateUpstreamCostGuard(a, s.currentTime()), a.UpdatedAt); err != nil {
		return nil, err
	}
	return s.GetCostGuard(ctx, id)
}

// Reuses the existing probe runner, with no upstream requests. Cursor is guarded
// by cycleMu, advances across cycles and wraps, so large fleets do not starve.
func (s *UpstreamBillingProbeService) runCostGuard(ctx context.Context) error {
	repo, ok := s.accountRepo.(upstreamCostGuardRepository)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows, err := repo.ListUpstreamCostGuardAccounts(ctx, s.costGuardCursor, 100)
	if err != nil {
		return err
	}
	for i := range rows {
		a := &rows[i]
		if _, err = repo.ApplyUpstreamCostGuard(ctx, a.ID, EvaluateUpstreamCostGuard(a, s.currentTime()), a.UpdatedAt); err != nil {
			return err
		}
		s.costGuardCursor = a.ID
	}
	if len(rows) < 100 {
		s.costGuardCursor = 0
	}
	return nil
}
