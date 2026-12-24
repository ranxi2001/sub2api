import type { Proxy } from '@/types'

export function eligibleOAuthProxy(proxy: Proxy): boolean {
  return proxy.protocol !== 'ipv6' && proxy.initial_static_eligible === true && proxy.status === 'active' &&
    !proxy.mihomo_node_id && (!proxy.fallback_mode || proxy.fallback_mode === 'none') &&
    !proxy.backup_proxy_id && (!proxy.expires_at || Date.parse(proxy.expires_at) > Date.now())
}

export function changeOAuthPool(current: readonly number[], candidates: readonly Proxy[], action: 'add' | 'remove'): number[] {
  const ids = new Set(current)
  for (const proxy of candidates) {
    if (action === 'remove') ids.delete(proxy.id)
    else if (eligibleOAuthProxy(proxy)) ids.add(proxy.id)
  }
  return [...ids].sort((a, b) => a - b)
}
