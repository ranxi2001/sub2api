export interface PoolErrorGuardConfig {
  enabled: boolean
  threshold_percent: number
  window_minutes: number
  min_samples: number
}
export function readPoolErrorGuard(credentials?: Record<string, unknown>): PoolErrorGuardConfig {
  const raw = credentials?.pool_error_guard as Partial<PoolErrorGuardConfig> | undefined
  return { enabled: raw?.enabled === true, threshold_percent: raw?.threshold_percent ?? 90,
    window_minutes: raw?.window_minutes ?? 5, min_samples: raw?.min_samples ?? 20 }
}
export function validPoolErrorGuard(c: PoolErrorGuardConfig): boolean {
  return !c.enabled || (Number.isFinite(c.threshold_percent) && c.threshold_percent > 0 && c.threshold_percent <= 100
    && Math.abs(c.threshold_percent * 100 - Math.round(c.threshold_percent * 100)) < 1e-8
    && Number.isInteger(c.window_minutes) && c.window_minutes >= 1 && c.window_minutes <= 60
    && Number.isInteger(c.min_samples) && c.min_samples >= 2 && c.min_samples <= 10000)
}
export function applyPoolErrorGuard(credentials: Record<string, unknown>, poolEnabled: boolean, value: PoolErrorGuardConfig): void {
  // Explicit false overwrites a saved policy even when the server merges credentials.
  credentials.pool_error_guard = { ...value, enabled: poolEnabled && value.enabled }
}
