import { apiClient } from '../client'
export interface FoundationScope { group_id: number; model: string; window_start: string; window_end: string }
export interface FoundationCandidate { account_id: number; name: string; platform: string; type: string; revision: number; schedulable: boolean; model_supported: boolean; config_eligible: boolean; backup_eligible: boolean; reasons: string[]; group_ids: number[] }
export interface FoundationRequest { id: number; kind: string; request_id: string; api_key_id: number; account_id: number | null; created_at: string; status: number; category: string; usage_recorded: boolean }
export interface Foundation { schema_version: number; evidence_id: string; observed_at: string; scope: FoundationScope; group_name: string; platform: string; sources: Record<string,string>; sla_scope: 'group'; sla: { sla: number; request_count_sla: number; error_count_sla: number } | null; capacity_errors: number; usage_rows: number; eligible_count: number; requests: FoundationRequest[]; candidates: FoundationCandidate[]; limitations: string[] }
export interface FallbackPolicy { id: number; revision: number; group_id: number; model: string; mode: 'disabled'|'observe'|'automatic'; backups: { account_id: number; revision: number }[]; min_errors: number; confirmation_seconds: number; cooldown_seconds: number; daily_limit: number }
export interface CapacityIncident { id: string; policy_id: number; policy_revision: number; scope: FoundationScope; status: string; reason: string; first_observed: string; last_observed: string; evidence_id: string; capacity_errors: number; eligible_count: number; account_id?: number; activated_at?: string; propagated_at?: string; recovery_usage: number; evidence?: Foundation }
export const aiOpsFoundationAPI = {
 async investigate(id: string): Promise<{id:string}> { return (await apiClient.post('/admin/ops/ai/investigations',{incident_id:id,cost_consent:true})).data },
 async read(groupId: number, model: string, minutes: number, signal?: AbortSignal): Promise<Foundation> {
  const end = new Date(); const start = new Date(end.getTime()-minutes*60000)
  return (await apiClient.get<Foundation>('/admin/ops/ai/foundation',{ params: { group_id: groupId,model,start_time:start.toISOString(),end_time:end.toISOString() },signal })).data
 },
 async policies(signal?: AbortSignal): Promise<{ items: FallbackPolicy[]; control_enabled: boolean }> { return (await apiClient.get('/admin/ops/ai/fallback-policy',{signal})).data },
 async save(policy: FallbackPolicy): Promise<FallbackPolicy> { return (await apiClient.put('/admin/ops/ai/fallback-policy',policy)).data },
 async incidents(signal?: AbortSignal): Promise<{items: CapacityIncident[]}> { return (await apiClient.get('/admin/ops/ai/incidents',{signal})).data },
}
