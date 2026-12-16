import { i18n } from '@/i18n'
import { formatDateTime } from '@/utils/format'

export type TeamBadgeColor = 'primary' | 'info' | 'success' | 'warning' | 'error' | 'neutral'

export function formatTeamUsd(value: number | null | undefined, digits = 2): string {
  const num = Number(value ?? 0)
  if (!Number.isFinite(num)) return `$${(0).toFixed(digits)}`
  const sign = num < 0 ? '-' : ''
  const abs = Math.abs(num)
  const resolvedDigits = abs > 0 && abs < 0.01 && digits < 4 ? 4 : digits
  return `${sign}$${abs.toFixed(resolvedDigits)}`
}

export function formatTeamDateTime(value: string | null | undefined): string {
  if (!value) return '—'
  const formatted = formatDateTime(value)
  return formatted || '—'
}

export function extractTeamErrorMessage(err: unknown, fallback: string): string {
  if (!err || typeof err !== 'object') return fallback
  const e = err as { message?: unknown; detail?: unknown; reason?: unknown }
  switch (e.reason) {
    case 'TEAM_VERIFICATION_FAILED': return i18n.global.t('teams.validation.passwordFailed')
    case 'TEAM_TOTP_REQUIRED':
    case 'TOTP_INVALID_CODE': return i18n.global.t('teams.validation.totpFailed')
    case 'TOTP_TOO_MANY_ATTEMPTS': return i18n.global.t('teams.validation.tryLater')
  }
  if (typeof e.message === 'string' && e.message.trim()) return e.message.trim()
  if (typeof e.detail === 'string' && e.detail.trim()) return e.detail.trim()
  return fallback
}

export function teamStatusColor(status: string | null | undefined): TeamBadgeColor {
  if (status === 'active') return 'success'
  if (status === 'disabled') return 'error'
  return 'neutral'
}

export function teamRoleColor(role: string | null | undefined): TeamBadgeColor {
  if (role === 'owner') return 'primary'
  if (role === 'admin') return 'info'
  return 'neutral'
}

export function teamMemberStatusColor(status: string | null | undefined): TeamBadgeColor {
  if (status === 'active') return 'success'
  if (status === 'suspended') return 'warning'
  if (status === 'removed') return 'error'
  return 'neutral'
}

export function teamInviteStatusColor(status: string | null | undefined): TeamBadgeColor {
  if (status === 'pending') return 'primary'
  if (status === 'accepted') return 'success'
  if (status === 'declined' || status === 'revoked') return 'neutral'
  if (status === 'expired') return 'warning'
  return 'neutral'
}

export function teamLedgerActionColor(action: string | null | undefined): TeamBadgeColor {
  if (action === 'deposit') return 'success'
  if (action === 'withdraw') return 'warning'
  if (action === 'admin_adjust') return 'primary'
  return 'neutral'
}

export function teamKeyStatusColor(status: string | null | undefined): TeamBadgeColor {
  if (status === 'active') return 'success'
  if (status === 'inactive') return 'neutral'
  if (status === 'quota_exhausted' || status === 'expired') return 'warning'
  if (status === 'disabled') return 'error'
  return 'neutral'
}
