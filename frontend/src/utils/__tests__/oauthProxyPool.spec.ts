import { describe, expect, it } from 'vitest'
import { changeOAuthPool } from '../oauthProxyPool'
import type { Proxy } from '@/types'
const proxy = (id: number, extra: Partial<Proxy> = {}) => ({ id, initial_static_eligible: true, status: 'active', fallback_mode: 'none', protocol: 'http', ...extra }) as Proxy
describe('OAuth pool membership', () => {
 it('never adds dedicated IPv6 addresses even when marked eligible', () => {
  expect(changeOAuthPool([], [proxy(7, { protocol: 'ipv6', host: '2001:db8::7', port: 0 })], 'add')).toEqual([])
 })
 it('keeps existing members and adds a large pool without duplicates', () => {
  const pool = Array.from({ length: 1000 }, (_, i) => proxy(i + 1))
  expect(changeOAuthPool([1, 2000], pool, 'add')).toEqual([...pool.map(p => p.id), 2000])
 })
 it('excludes unsafe or unavailable proxies on add but permits removing them', () => {
  const candidates = [proxy(1, { fallback_mode: 'direct' }), proxy(2, { initial_static_eligible: false }), proxy(3, { status: 'inactive' }), proxy(4, { expires_at: '2000-01-01T00:00:00Z' }), proxy(5, { mihomo_node_id: 'managed' }), proxy(6)]
  expect(changeOAuthPool([9], candidates, 'add')).toEqual([6, 9])
  expect(changeOAuthPool([1, 2, 3, 4, 5, 9], candidates, 'remove')).toEqual([9])
 })
})
