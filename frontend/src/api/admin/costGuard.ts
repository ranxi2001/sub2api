import { apiClient } from '../client'

export interface CostGuardConfig {
  enabled: boolean
  auto_resume: boolean
  max_rate_multiplier: number
  max_age_seconds: number
  hysteresis_percent: number
}
export interface CostGuardVerdict {
  status: string
  reason: string
  source: string
  rate?: number
  observed_at?: string
  checked_at: string
  held: boolean
}
export interface CostGuardView {
  config: CostGuardConfig
  revision: string
  evaluation: CostGuardVerdict
  state?: CostGuardVerdict
}
export const getCostGuard = async (id: number, signal?: AbortSignal) =>
  (await apiClient.get<CostGuardView>(`/admin/accounts/${id}/cost-guard`, { signal })).data
export const saveCostGuard = async (id: number, config: CostGuardConfig, revision: string, signal?: AbortSignal) =>
  (await apiClient.put<CostGuardView>(`/admin/accounts/${id}/cost-guard`, { config, revision }, { signal })).data
