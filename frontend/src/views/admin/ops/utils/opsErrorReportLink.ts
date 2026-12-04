import type { LocationQuery } from 'vue-router'
import type { OpsErrorListQueryParams } from '@/api/admin/ops'

// Email links use instants, not calendar days. Retain the exact exclusive upper
// bound; the normal UsageView date picker still uses its existing day semantics.
export function readOpsErrorReportLink(query: LocationQuery): OpsErrorListQueryParams | null {
  const one = (key: string) => typeof query[key] === 'string' ? query[key] as string : undefined
  if (one('tab') !== 'errors') return null
  const start = one('start_date'), end = one('end_date')
  const instant = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/
  if (!start || !end || !instant.test(start) || !instant.test(end) || !Number.isFinite(Date.parse(start)) || !Number.isFinite(Date.parse(end)) || Date.parse(end) <= Date.parse(start)) return null
  const result: OpsErrorListQueryParams = { start_time: start, end_time: end }
  for (const key of ['report_key', 'reason_key'] as const) {
    const value = one(key)
    if (value && !/^[a-f0-9]{32}$/.test(value)) return null
    if (value) result[key] = value
  }
  for (const key of ['account_id', 'group_id'] as const) {
    const raw = one(key)
    if (raw !== undefined) {
      const value = Number(raw)
      if (!Number.isSafeInteger(value) || value <= 0) return null
      result[key] = value
    }
  }
  for (const key of ['client_status', 'upstream_status'] as const) {
    const raw = one(key)
    if (raw !== undefined) {
      const value = Number(raw)
      if (!Number.isInteger(value) || (value !== 0 && (value < 100 || value > 599))) return null
      result[key] = value
    }
  }
  for (const key of ['platform', 'model', 'error_code'] as const) {
    const value = one(key)
    if (value) result[key] = value
  }
  const mode = one('report_balance_mode')
  if (mode && !['hide', 'collapse', 'all'].includes(mode)) return null
  if (mode) result.report_balance_mode = mode
  return result
}
