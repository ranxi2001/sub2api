import type { ApiKey } from '@/types'

// Adapted from kiss-kedaya/sub2api 7c17e8a01fcdd2cb2afcc2137269a91f6e57133d:
// choose a client, then a user's Key, then configure it. Protocol support stays
// with this fork's UseKeyModal and CC Switch adapter; no imported model catalog.
export type ConnectClient = 'claude' | 'codex' | 'gemini' | 'ccswitch'
export const CONNECT_CLIENTS: ConnectClient[] = ['claude', 'codex', 'gemini', 'ccswitch']

export function isConnectKeyUsable(key: ApiKey, now = Date.now()): boolean {
  return key.status === 'active' && !!key.key?.trim() && !!key.group &&
    key.group.status === 'active' &&
    (!key.expires_at || Date.parse(key.expires_at) > now) &&
    (!key.quota || key.quota_used < key.quota)
}

export function supportsConnectClient(key: ApiKey, client: ConnectClient): boolean {
  const platform = key.group?.platform
  if (!platform || platform === 'typesafe') return false
  if (client === 'ccswitch') {
    // The existing adapter only defines explicit endpoints for these platforms.
    return ['anthropic', 'openai', 'gemini', 'antigravity', 'grok'].includes(platform)
  }
  if (client === 'gemini') return platform === 'gemini' || platform === 'antigravity'
  if (client === 'claude' && platform === 'openai') return !!key.group?.allow_messages_dispatch
  if (client === 'claude' && platform === 'gemini') return false
  return true
}
