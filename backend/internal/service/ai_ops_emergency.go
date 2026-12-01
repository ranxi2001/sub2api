package service

import (
	"context"
	"time"
)

type AIOpsBackup struct {
	AccountID int64 `json:"account_id"`
	Revision  int64 `json:"revision"`
}
type AIOpsFallbackPolicy struct {
	ID                  int64         `json:"id"`
	Revision            int64         `json:"revision"`
	GroupID             int64         `json:"group_id"`
	Model               string        `json:"model"`
	Mode                string        `json:"mode"`
	Backups             []AIOpsBackup `json:"backups"`
	MinErrors           int64         `json:"min_errors"`
	ConfirmationSeconds int           `json:"confirmation_seconds"`
	CooldownSeconds     int           `json:"cooldown_seconds"`
	DailyLimit          int           `json:"daily_limit"`
}

func (p AIOpsFallbackPolicy) Valid() bool {
	if p.GroupID <= 0 || !aiOpsModelName.MatchString(p.Model) || p.Revision < 0 || p.ID < 0 {
		return false
	}
	if p.Mode != "disabled" && p.Mode != "observe" && p.Mode != "automatic" {
		return false
	}
	if p.MinErrors < 1 || p.MinErrors > 10000 || p.ConfirmationSeconds < 15 || p.ConfirmationSeconds > 600 || p.CooldownSeconds < 60 || p.CooldownSeconds > 86400 || p.DailyLimit < 1 || p.DailyLimit > 100 {
		return false
	}
	if len(p.Backups) > 20 || (p.Mode == "automatic" && len(p.Backups) == 0) {
		return false
	}
	seen := map[int64]bool{}
	for _, b := range p.Backups {
		if b.AccountID <= 0 || b.Revision < 0 || seen[b.AccountID] {
			return false
		}
		seen[b.AccountID] = true
	}
	return true
}

type AIOpsCapacityIncident struct {
	ActionEvidence  *AIOpsFoundation `json:"action_evidence,omitempty"`
	ID              string           `json:"id"`
	PolicyID        int64            `json:"policy_id"`
	PolicyRevision  int64            `json:"policy_revision"`
	Scope           AIOpsScope       `json:"scope"`
	Status          string           `json:"status"`
	Reason          string           `json:"reason"`
	FirstObserved   time.Time        `json:"first_observed"`
	LastObserved    time.Time        `json:"last_observed"`
	EvidenceID      string           `json:"evidence_id"`
	CapacityErrors  int64            `json:"capacity_errors"`
	EligibleCount   int              `json:"eligible_count"`
	AccountID       int64            `json:"account_id,omitempty"`
	AccountRevision int64            `json:"account_revision,omitempty"`
	ActivatedAt     *time.Time       `json:"activated_at,omitempty"`
	PropagatedAt    *time.Time       `json:"propagated_at,omitempty"`
	RecoveryUsage   int64            `json:"recovery_usage"`
	Evidence        *AIOpsFoundation `json:"evidence,omitempty"`
}
type AIOpsEmergencyRepository interface {
	ListAIOpsFallbackPolicies(context.Context) ([]AIOpsFallbackPolicy, error)
	SaveAIOpsFallbackPolicy(context.Context, AIOpsFallbackPolicy, int64) (AIOpsFallbackPolicy, error)
	ListAIOpsCapacityIncidents(context.Context) ([]AIOpsCapacityIncident, error)
	AIOpsEmergencyTick(context.Context, bool, func(context.Context, AIOpsScope) (AIOpsFoundation, error)) error
}

func (s *OpsService) AIOpsEmergencyRepository() (AIOpsEmergencyRepository, error) {
	if s == nil {
		return nil, ErrAIOpsUnavailable
	}
	r, ok := s.accountRepo.(AIOpsEmergencyRepository)
	if !ok {
		return nil, ErrAIOpsUnavailable
	}
	return r, nil
}

// EmergencyBackupBalance uses the existing account balance projection; stale,
// unsupported, shared-wallet-only or missing observations cannot authorize an opening.
func EmergencyBackupBalance(a *Account, now time.Time) string {
	if a == nil || a.Type != AccountTypeAPIKey {
		return "balance_unconfirmed"
	}
	if snapshot := decodeUpstreamBillingProbeSnapshot(a.Extra); snapshot != nil && snapshot.Balance != nil {
		if valid, ok := snapshot.Balance.Data["is_valid"].(bool); ok && !valid {
			return "balance_exhausted"
		}
	}
	b := opsBalanceAccount(a, now)
	if b.Balance == nil {
		return "balance_unconfirmed"
	}
	if *b.Balance <= 0 {
		return "balance_exhausted"
	}
	return ""
}
