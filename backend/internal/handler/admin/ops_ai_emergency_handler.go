package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"net/http"
	"time"
)

func (h *OpsHandler) GetAIOpsFallback(c *gin.Context) {
	if !allowAIOps(c) {
		return
	}
	repo, err := h.opsService.AIOpsEmergencyRepository()
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	policies, err := repo.ListAIOpsFallbackPolicies(c.Request.Context())
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	response.Success(c, gin.H{"items": policies, "control_enabled": h.opsService.AIOpsControlEnabled()})
}
func (h *OpsHandler) SaveAIOpsFallback(c *gin.Context) {
	if !allowAIOps(c) {
		return
	}
	repo, err := h.opsService.AIOpsEmergencyRepository()
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	var p service.AIOpsFallbackPolicy
	if !aiOpsDecode(c, &p, 16384) {
		return
	}
	if !p.Valid() {
		response.BadRequest(c, "Invalid fallback scope or budget")
		return
	}
	if p.Mode == "automatic" && !h.opsService.AIOpsControlEnabled() {
		aiOpsControlError(c, service.ErrAIOpsUnavailable)
		return
	}
	p, err = repo.SaveAIOpsFallbackPolicy(c.Request.Context(), p, aiOpsActor(c))
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"config_version": p.Revision, "group_id": p.GroupID, "enabled": p.Mode == "automatic"})
	response.Success(c, p)
}
func (h *OpsHandler) GetAIOpsIncidents(c *gin.Context) {
	if !allowAIOps(c) {
		return
	}
	repo, err := h.opsService.AIOpsEmergencyRepository()
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	items, err := repo.ListAIOpsCapacityIncidents(c.Request.Context())
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	response.Success(c, gin.H{"items": items, "limit": 50})
}

func (h *OpsHandler) InvestigateAIOpsIncident(c *gin.Context) {
	if !allowAIOps(c) {
		return
	}
	var input struct {
		IncidentID  string `json:"incident_id"`
		CostConsent bool   `json:"cost_consent"`
	}
	if !aiOpsDecode(c, &input, 1024) {
		return
	}
	if _, err := uuid.Parse(input.IncidentID); err != nil || !input.CostConsent {
		response.BadRequest(c, "Incident and cost consent required")
		return
	}
	repo, err := h.opsService.AIOpsEmergencyRepository()
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	items, err := repo.ListAIOpsCapacityIncidents(c.Request.Context())
	if err != nil {
		aiOpsControlError(c, err)
		return
	}
	for _, v := range items {
		if v.ID != input.IncidentID {
			continue
		}
		if v.Evidence == nil || time.Since(v.Evidence.ObservedAt) > 24*time.Hour {
			response.BadRequest(c, "Incident evidence from the last 24 hours required")
			return
		}
		accounts := []map[string]any{}
		for _, a := range v.Evidence.Candidates {
			accounts = append(accounts, map[string]any{"account_id": a.ID, "revision": a.Revision, "schedulable": a.Schedulable, "model_supported": a.ModelSupported, "config_eligible": a.ConfigEligible, "backup_eligible": a.BackupEligible, "reasons": a.Reasons})
		}
		var sla any
		slaStatus := "unavailable"
		if m := v.Evidence.SLA; m != nil {
			sla = map[string]any{"sla": m.SLA, "request_count_sla": m.RequestCountSLA, "error_count_sla": m.ErrorCountSLA}
			slaStatus = "ok"
		}
		payload := map[string]any{"incident_id": v.ID, "evidence_id": v.EvidenceID, "group_id": v.Scope.GroupID, "window": map[string]string{"start": v.Evidence.Scope.Start.Format(time.RFC3339Nano), "end": v.Evidence.Scope.End.Format(time.RFC3339Nano)}, "observed_at": v.Evidence.ObservedAt.Format(time.RFC3339Nano), "policy_revision": v.PolicyRevision, "capacity_errors": v.Evidence.CapacityErrors, "usage_rows": v.Evidence.UsageRows, "eligible_count": v.Evidence.EligibleCount, "sources": map[string]string{"requests": v.Evidence.Sources["requests"], "scheduling": v.Evidence.Sources["scheduling"], "sla": slaStatus}, "accounts": accounts, "sla": sla}
		var run aiOpsRun
		status, err := h.aiOps.requestBody(c.Request.Context(), http.MethodPost, "/v1/investigations", payload, &run)
		if err != nil || !validAIOpsRun(&run) || run.GroupID != v.Scope.GroupID || run.Incident == nil || run.Incident.IncidentID != v.ID || run.Incident.EvidenceID != v.EvidenceID {
			aiOpsProxyError(c, aiOpsErrorStatus(status, err))
			return
		}
		normalizeAIOpsRun(&run)
		response.Accepted(c, run)
		return
	}
	response.NotFound(c, "Incident not found")
}
