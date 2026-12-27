import type { ApiKey } from '@/types'
import { apiClient } from './client'

export function canChat(key: ApiKey) {
  return !!key.key && !key.pelican_self_test && key.status === 'active' &&
    !!(key.group_id || key.group_ids?.length) && !key.ip_whitelist?.length && !key.ip_blacklist?.length &&
    (!key.expires_at || Date.parse(key.expires_at) > Date.now()) &&
    (!key.quota || key.quota_used < key.quota)
}

export async function openChat(id?: number) {
  const { data } = await apiClient.post('/web-chat/session', id === undefined ? {} : { key_id: id })
  if (!data?.token) throw new Error('Web chat unavailable')
  // Open WebUI uses this storage key. Never copy a Sub2 credential here.
  localStorage.setItem('token', data.token)
  window.location.assign('/chat/')
}
