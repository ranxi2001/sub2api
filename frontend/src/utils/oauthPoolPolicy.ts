export interface OAuthPoolPolicy {
  observe_only: boolean
  scope: 'all' | 'accounts' | 'groups'
  oauth_ids: number[]
  group_ids: number[]
  capacity_enabled: boolean
  metric_enabled: boolean
  capacity_mode: 'available' | 'quota'
  combination: 'any' | 'all'
  available_threshold: number
  minimum_samples: number
  trigger_seconds: number
  recovery_action: 'keep' | 'disable' | 'pause'
  recovery_available: number
  recovery_seconds: number
  pause_minutes: number
  cooldown_seconds: number
  timezone: string
  cancel_pending: boolean
}
export interface OAuthPoolState {
  revision: string
  phase: string
  active: boolean
  since?: string
  last_action?: string
  observation: { quota_samples?: number; oldest_observation?: string; at: string; total: number; available: number; exhausted: number; unknown: number; blocked: number; mean_remaining: number; median_remaining: number; next_reset?: string; inventory_ok: boolean; metric?: number; samples: number }
  history: { at: string; account_id: number; action: string; result: string }[]
}
export function defaultOAuthPoolPolicy(): OAuthPoolPolicy {
  return { observe_only: false, scope: 'all', oauth_ids: [], group_ids: [], capacity_enabled: true, metric_enabled: true, capacity_mode: 'available', combination: 'any', available_threshold: 0, minimum_samples: 1, trigger_seconds: 0, recovery_action: 'keep', recovery_available: 1, recovery_seconds: 300, pause_minutes: 180, cooldown_seconds: 60, timezone: 'Asia/Shanghai', cancel_pending: false }
}
export function oauthPoolPolicyError(p?: OAuthPoolPolicy): string | null {
  if (!p) return null
  const validIDs = (ids: number[]) => Array.isArray(ids) && ids.length <= 1000 && new Set(ids).size === ids.length && ids.every(id => Number.isSafeInteger(id) && id > 0)
  if (!['all', 'accounts', 'groups'].includes(p.scope) || !['available', 'quota'].includes(p.capacity_mode) || !['any', 'all'].includes(p.combination) || !['keep', 'disable', 'pause'].includes(p.recovery_action) ||
    !p.capacity_enabled && !p.metric_enabled || !validIDs(p.oauth_ids) || !validIDs(p.group_ids) || p.scope === 'accounts' && !p.oauth_ids.length || p.scope === 'groups' && !p.group_ids.length ||
    !Number.isInteger(p.available_threshold) || p.available_threshold < 0 || p.available_threshold > 10000 || !Number.isInteger(p.recovery_available) || p.recovery_available <= p.available_threshold || p.recovery_available > 10000 ||
    !Number.isInteger(p.minimum_samples) || p.minimum_samples < 1 || p.minimum_samples > 10000000 || !Number.isInteger(p.pause_minutes) || p.pause_minutes < 1 || p.pause_minutes > 43200 ||
    [p.trigger_seconds, p.recovery_seconds, p.cooldown_seconds].some(n => !Number.isInteger(n) || n < 0 || n > 86400)) return 'autoConfig.pool.invalid'
  try { new Intl.DateTimeFormat('en', { timeZone: p.timezone }) } catch { return 'autoConfig.pool.invalid' }
  return null
}
