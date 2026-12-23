import type { EmailCodeProtection } from '@/api/admin/settings'

export const defaultEmailCodeProtection: EmailCodeProtection = {
  enabled: false,
  window_minutes: 10,
  ip_max: 20,
  user_max: 8,
  email_max: 4,
  ip_distinct_max: 8,
  user_distinct_max: 4,
  cooldown_seconds: 60,
  user_block_minutes: 15,
  shared_per_minute: 60,
  reserve_per_minute: 5,
}

export const emailCodeLimits = [
  { key: 'window_minutes', min: 1, max: 60 },
  { key: 'cooldown_seconds', min: 60, max: 3600 },
  { key: 'ip_max', min: 1, max: 10000 },
  { key: 'ip_distinct_max', min: 1, max: 10000 },
  { key: 'user_max', min: 1, max: 1000 },
  { key: 'user_distinct_max', min: 2, max: 1000 },
  { key: 'email_max', min: 1, max: 1000 },
  { key: 'user_block_minutes', min: 1, max: 1440 },
  { key: 'shared_per_minute', min: 1, max: 10000 },
  { key: 'reserve_per_minute', min: 1, max: 1000 },
] as const

export function invalidEmailCodeLimit(policy: EmailCodeProtection) {
  return emailCodeLimits.find(({ key, min, max }) => {
    const value = policy[key]
    return !Number.isInteger(value) || value < min || value > max
  })
}
