import { flushWorkspaceLogout, storeWorkspace } from './webChatSync'
import type { ApiKey } from '@/types'
import { apiClient } from './client'
import { storedLoginFor } from './sessionLifecycle'
import { getStoredUserID, refreshAuthTokens } from './tokenRefresh'

export function canChat(key: ApiKey) {
  return !!key.key && !key.pelican_self_test && key.status === 'active' &&
    !!(key.group_id || key.group_ids?.length) && !key.ip_whitelist?.length && !key.ip_blacklist?.length &&
    (!key.expires_at || Date.parse(key.expires_at) > Date.now()) &&
    (!key.quota || key.quota_used < key.quota)
}

export async function openChat(id?: number) {
  const owner = getStoredUserID()
  if (owner === null) throw new Error('Web chat unavailable')
  // A workspace grant snapshots the access JWT for up to twenty minutes.
  // Renew before entering, without extending or silently replacing an active grant.
  const login = storedLoginFor(owner)
  if (login && login.expiresAt <= Date.now() + 20 * 60_000) {
    await refreshAuthTokens({ failedAccessToken: login.access })
    if (getStoredUserID() !== owner || !localStorage.getItem('auth_token')) {
      throw new Error('Web chat unavailable')
    }
  }
  if (!(await flushWorkspaceLogout()) || getStoredUserID() !== owner) throw new Error('Pending logout')
  const { data } = await apiClient.post('/web-chat/session', id === undefined ? {} : { key_id: id })
  // A different tab may have logged out or switched accounts during sign-in.
  // Compare owners, not raw tokens: the API client can refresh the same session.
  if (!data?.token || !localStorage.getItem('auth_token') || getStoredUserID() !== owner) {
    throw new Error('Web chat unavailable')
  }
  // Open WebUI uses this storage key. Never copy a Sub2 credential here.
  if (data.owner != null && data.owner !== owner) throw new Error('Workspace changed')
  storeWorkspace({ ...data, owner })
  window.location.assign('/chat/')
}
