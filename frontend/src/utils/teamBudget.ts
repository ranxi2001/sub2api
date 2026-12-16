export interface TeamBudget {
  used: number
  limit: number
  remaining: number | null
  percent: number | null
  threshold: 0 | 80 | 95 | 100
}

export function teamBudget(usage: number | null | undefined, cap: number | null | undefined): TeamBudget {
  const used = Math.max(0, usage || 0)
  const limit = Math.max(0, cap || 0)
  const percent = limit > 0 ? used * 100 / limit : null
  const threshold = percent == null || percent < 80 ? 0 : percent >= 100 ? 100 : percent >= 95 ? 95 : 80
  return {
    used, limit, threshold,
    remaining: limit > 0 ? Math.max(0, limit - used) : null,
    percent: percent == null ? null : Math.floor(percent * 10) / 10,
  }
}

export function nextQuotaMonth(now: Date) {
  return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + 1, 1)).toISOString().slice(0, 10)
}
