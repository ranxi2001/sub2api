export type Curve = 'linear' | 'reciprocal'
export type Overrides = Record<number, number>
export interface Draft {
  revision: number
  top_n: number
  min_spend: string
  margin_reduction_bps: number
  algorithm: Curve
  group_margin_bps?: Overrides
}
export interface Quote {
  group_id: number
  group_name: string
  group_rate: number
  floor: number | null
  accounts: number
  known_costs: number
  group_spent: number
  min_rate: number | null
  max_rate: number | null
  live_rate: number | null
  manual_rate: number | null
  estimated_rate: number | null
  margin_reduction_percent: number
}
export interface PreviewRow {
  rank: number
  user_id: number
  spent: number
  margin_reduction_percent: number
  groups: Quote[]
}
export interface Report {
  day: string
  start_at: string
  end_at: string
  requests: number
  payers: number
  spent: number
  rows: PreviewRow[]
}

export function curveWeight(rank: number, n: number, curve: Curve) {
  if (rank <= 5) return curve === 'linear' ? (9 - rank) / 8 : 4 / (rank + 3)
  const progress = (rank - 5) / (n - 5)
  return curve === 'linear' ? 0.5 - 0.4 * progress : 0.5 / (1 + 4 * progress)
}

export const currentRate = (g: Quote) => g.manual_rate ?? g.group_rate
export const projectedRate = (g: Quote) => g.estimated_rate ?? currentRate(g)
export function quoteStatus(g: Quote) {
  if (g.estimated_rate !== null) return 'improved'
  if (!g.margin_reduction_percent) return 'noReduction'
  if (!g.accounts || g.known_costs < g.accounts) return 'missingCost'
  if (!g.floor) return 'noFloor'
  if (g.floor >= g.group_rate) return 'noMargin'
  if (g.manual_rate !== null && g.manual_rate < g.group_rate) return 'keepManual'
  return 'rounded'
}
