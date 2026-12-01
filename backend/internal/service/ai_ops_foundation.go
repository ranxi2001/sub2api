package service

import (
	"context"
	"regexp"
	"time"
)

// Foundation is independent of the paid diagnostic companion and never writes accounts.
type AIOpsScope struct {
	GroupID int64     `json:"group_id"`
	Model   string    `json:"model"`
	Start   time.Time `json:"window_start"`
	End     time.Time `json:"window_end"`
}

var aiOpsModelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

func (s AIOpsScope) Valid(now time.Time) bool {
	return s.GroupID > 0 && aiOpsModelName.MatchString(s.Model) && !s.Start.IsZero() && s.End.After(s.Start) && s.End.Sub(s.Start) <= time.Hour && !s.End.After(now.Add(5*time.Second))
}

type AIOpsRequestEvidence struct {
	ID            int64     `json:"id"`
	Kind          string    `json:"kind"`
	RequestID     string    `json:"request_id"`
	APIKeyID      int64     `json:"api_key_id"`
	AccountID     *int64    `json:"account_id"`
	CreatedAt     time.Time `json:"created_at"`
	Status        int       `json:"status"`
	Category      string    `json:"category"`
	UsageRecorded bool      `json:"usage_recorded"`
}
type AIOpsCandidate struct {
	ID             int64    `json:"account_id"`
	Name           string   `json:"name"`
	Platform       string   `json:"platform"`
	Type           string   `json:"type"`
	Revision       int64    `json:"revision"`
	Schedulable    bool     `json:"schedulable"`
	ModelSupported bool     `json:"model_supported"`
	ConfigEligible bool     `json:"config_eligible"`
	BackupEligible bool     `json:"backup_eligible"`
	Reasons        []string `json:"reasons"`
	GroupIDs       []int64  `json:"group_ids"`
}
type AIOpsFoundation struct {
	SchemaVersion  int                    `json:"schema_version"`
	EvidenceID     string                 `json:"evidence_id"`
	ObservedAt     time.Time              `json:"observed_at"`
	Scope          AIOpsScope             `json:"scope"`
	GroupName      string                 `json:"group_name"`
	Platform       string                 `json:"platform"`
	Sources        map[string]string      `json:"sources"`
	SLA            *OpsDashboardOverview  `json:"sla"`
	SLAScope       string                 `json:"sla_scope"`
	CapacityErrors int64                  `json:"capacity_errors"`
	UsageRows      int64                  `json:"usage_rows"`
	EligibleCount  int                    `json:"eligible_count"`
	Requests       []AIOpsRequestEvidence `json:"requests"`
	Candidates     []AIOpsCandidate       `json:"candidates"`
	Limitations    []string               `json:"limitations"`
}
type AIOpsFoundationRepository interface {
	AIOpsFoundation(context.Context, AIOpsScope) (AIOpsFoundation, error)
}

func (s *OpsService) GetAIOpsFoundation(ctx context.Context, scope AIOpsScope) (AIOpsFoundation, error) {
	if !scope.Valid(time.Now()) || s == nil {
		return AIOpsFoundation{}, ErrAIOpsBlocked
	}
	repo, ok := s.accountRepo.(AIOpsFoundationRepository)
	if !ok {
		return AIOpsFoundation{}, ErrAIOpsUnavailable
	}
	result, err := repo.AIOpsFoundation(ctx, scope)
	if err != nil {
		return result, err
	}
	overview, err := s.GetDashboardOverview(ctx, &OpsDashboardFilter{StartTime: scope.Start, EndTime: scope.End, GroupID: &scope.GroupID, QueryMode: OpsQueryModeRaw})
	if err != nil || overview == nil {
		result.Sources["sla"] = "unavailable"
	} else {
		overview.SystemMetrics = nil
		overview.JobHeartbeats = nil
		result.SLA = overview
		result.Sources["sla"] = "ok"
	}
	return result, nil
}
