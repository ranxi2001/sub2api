import { beforeEach, describe, expect, it, vi } from 'vitest'

const { get, put, post } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, put, post } }))

import { getAll, getAllWithCount, list, proxiesAPI } from '@/api/admin/proxies'

describe('native IPv6 endpoints', () => {
  const path = '/admin/proxies/native-ipv6'
  it('reads status and sends only the automatic assignment switch', async () => {
    const status = { configured: true, auto_assign: false }
    get.mockResolvedValueOnce({ data: status })
    put.mockResolvedValueOnce({ data: status })
    await expect(proxiesAPI.getNativeIpv6Status()).resolves.toBe(status)
    expect(get).toHaveBeenCalledWith(path)
    await expect(proxiesAPI.updateNativeIpv6(false)).resolves.toBe(status)
    expect(put).toHaveBeenCalledWith(path, { auto_assign: false })
  })

  it('uses a separate idempotency key for each deliberate allocation', async () => {
    const proxy = { id: 31, protocol: 'ipv6', host: '2001:db8::31', port: 0 }
    post.mockResolvedValue({ data: proxy })
    await expect(proxiesAPI.allocateNativeIpv6()).resolves.toBe(proxy)
    await proxiesAPI.allocateNativeIpv6()
    expect(post).toHaveBeenCalledWith(path + '/allocate', {}, {
      headers: { 'Idempotency-Key': expect.stringMatching(/^native-ipv6-.+/) }
    })
    expect(post.mock.calls[0][2].headers['Idempotency-Key']).not.toBe(post.mock.calls[1][2].headers['Idempotency-Key'])
  })

  it.each([null, { id: 0, protocol: 'ipv6', host: '2001:db8::1' }, { id: 1, protocol: 'http' }])(
    'rejects an invalid allocation instead of selecting a direct connection: %j', async data => {
      post.mockResolvedValueOnce({ data })
      await expect(proxiesAPI.allocateNativeIpv6()).rejects.toThrow()
    })
})

describe.each([
  { name: 'paginated list', load: () => list(), wrap: (items: unknown[]) => ({ items, total: items.length, pages: 1 }) },
  { name: 'account selector', load: getAll, wrap: (items: unknown[]) => items },
  { name: 'account selector with counts', load: getAllWithCount, wrap: (items: unknown[]) => items },
])('$name', ({ load, wrap }) => {
  beforeEach(() => { get.mockReset() })

  it.each(['', undefined, null, {}, { items: null }, { items: {} }])(
    'rejects an empty or malformed successful response: %j',
    async (data) => {
      get.mockResolvedValue({ data })
      await expect(load()).rejects.toThrow('Invalid proxy list response')
    },
  )

  it.each([{ items: [] }, { items: [{ id: 1, name: 'valid proxy' }] }])('preserves valid rows: %j', async ({ items }) => {
    const data = wrap(items)
    get.mockResolvedValue({ data })
    await expect(load()).resolves.toBe(data)
  })
})
