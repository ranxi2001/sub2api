import type { Account } from '@/types'

export type VideoReadMode = 'inherit' | 'enabled' | 'disabled' | 'auto'
export type VideoAudioMode = 'frames' | 'auto' | 'required'

export function videoAudioMode(value: unknown): VideoAudioMode {
  return value === 'auto' ? 'auto' : value === true ? 'required' : 'frames'
}

// Keep the two existing modes boolean for older gateways.
export function videoAudioSetting(mode: VideoAudioMode): boolean | 'auto' {
  return mode === 'auto' ? 'auto' : mode === 'required'
}

type VideoAccount = Pick<Account, 'platform' | 'type' | 'parent_account_id' | 'credentials' | 'extra'>

export function isVideoOAuthIdentity(account: VideoAccount): boolean {
  if (account.platform !== 'openai' || account.type !== 'oauth' || account.parent_account_id != null) return false
  const { credentials, extra } = account
  const unsupported = ['agentidentity', 'agent_identity', 'personalaccesstoken', 'personal_access_token', 'pat']
  if ([credentials?.auth_mode, credentials?.openai_auth_mode].some(mode =>
    unsupported.includes(String(mode ?? '').trim().toLowerCase())
  )) return false
  return extra?.openai_connections_managed !== true
}

export function isDirectVideoOAuth(account: VideoAccount): boolean {
  const { extra } = account
  return isVideoOAuthIdentity(account) && ![extra?.openai_passthrough, extra?.openai_oauth_passthrough,
    extra?.openai_siwc, extra?.openai_prism_browser, extra?.openai_excel_bps].includes(true)
}

export function videoReadMode(value: unknown): VideoReadMode {
  return value === true ? 'enabled' : value === false ? 'disabled' : 'inherit'
}

function openAIOverrides(extra?: Record<string, unknown>) {
  const source = extra?.openai
  return source && typeof source === 'object' && !Array.isArray(source)
    ? source as Record<string, unknown> : undefined
}

export function accountVideoReadMode(extra?: Record<string, unknown>): VideoReadMode {
  if (extra?.codex_video_read_bridge === 'auto') return 'auto'
  // A cleared top-level override takes precedence over stale legacy settings.
  if (extra?.codex_video_read_bridge === null) return 'inherit'
  const nested = openAIOverrides(extra)
  return videoReadMode([
    extra?.codex_video_read_bridge, extra?.codex_video_read_bridge_enabled,
    nested?.codex_video_read_bridge, nested?.codex_video_read_bridge_enabled
  ].find(value => typeof value === 'boolean'))
}

// Single-account updates replace extra. Bulk updates merge it and need explicit nulls.
export function writeVideoReadMode(extra: Record<string, unknown>, mode: VideoReadMode, bulk = false) {
  const setting = mode === 'auto' ? 'auto' : mode === 'enabled'
  delete extra.codex_video_read_probe
  if (bulk) {
    extra.codex_video_read_bridge_enabled = null
    extra.codex_video_read_bridge = mode === 'inherit' ? null : setting
    return
  }
  delete extra.codex_video_read_bridge_enabled
  const nested = openAIOverrides(extra)
  if (nested && ('codex_video_read_bridge' in nested || 'codex_video_read_bridge_enabled' in nested)) {
    const next = { ...nested }
    delete next.codex_video_read_bridge
    delete next.codex_video_read_bridge_enabled
    if (Object.keys(next).length) extra.openai = next
    else delete extra.openai
  }
  if (mode === 'inherit') delete extra.codex_video_read_bridge
  else extra.codex_video_read_bridge = setting
}
