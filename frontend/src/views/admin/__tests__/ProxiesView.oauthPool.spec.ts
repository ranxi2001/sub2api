import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { shallowMount, flushPromises, type VueWrapper } from '@vue/test-utils'
import ProxiesView from '../ProxiesView.vue'
const { route, list, getById, getConfig, savePool, showError } = vi.hoisted(() => ({ route: { hash: '' }, list: vi.fn(), getById: vi.fn(), getConfig: vi.fn(), savePool: vi.fn(), showError: vi.fn() }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('@/api/admin', () => ({ adminAPI: { proxies: { list, getById, getAllWithCount: vi.fn().mockResolvedValue([]) } } }))
vi.mock('@/api/admin/autoConfig', () => ({ getAutoConfig: getConfig, saveOAuthProxyPool: savePool }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError }) }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n: () => ({ t: (key: string) => key }) }))
let wrapper: VueWrapper
const proxies = Array.from({ length: 212 }, (_, i) => ({ id: i + 1, name: `CSV-US-${i}`, initial_static_eligible: true, protocol: 'http', status: 'active', fallback_mode: 'none' }))
const mountView = () => shallowMount(ProxiesView, { global: { plugins: [createPinia()], stubs: {
 AppLayout: { template: '<div><slot /></div>' },
 TablePageLayout: { template: '<div><slot name="actions" /><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
 DataTable: { props: ['data'], template: '<div data-testid="proxy-rows">{{ data.map(p => p.id).join(",") }}</div>' }
} } })
beforeEach(() => {
 vi.clearAllMocks(); route.hash = ''
 getConfig.mockResolvedValue({ static_proxy_ids: [999], revision: 'fresh', auto_proxy_enabled: true })
 savePool.mockImplementation(async ids => ({ static_proxy_ids: ids, revision: 'saved' }))
 list.mockImplementation(async (page, size) => ({ items: proxies.slice((page - 1) * size, page * size), total: proxies.length, pages: Math.ceil(proxies.length / size), page }))
 getById.mockReset().mockImplementation(async id => {
  const proxy = proxies.find(proxy => proxy.id === id)
  if (!proxy) throw { status: 404 }
  return proxy
 })
})
afterEach(() => { if (wrapper?.exists()) wrapper.unmount() })
describe('OAuth pool in IP management', () => {
 it('adds all 212 filtered results without a new selection step and preserves existing members', async () => {
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-add"]').trigger('click'); await flushPromises()
  expect(savePool).toHaveBeenCalledWith([...proxies.map(p => p.id), 999], 'fresh')
  expect(list.mock.calls.some(([page, size]) => page === 3 && size === 100)).toBe(true)
  expect(showError).not.toHaveBeenCalled()
 })
 it('shows only pool members in the existing IP table', async () => {
  route.hash = '#oauth'; getConfig.mockResolvedValue({ static_proxy_ids: [2, 205], revision: 'fresh' })
  wrapper = mountView(); await flushPromises()
  expect(wrapper.get('[data-testid="proxy-rows"]').text()).toBe('2,205')
  expect(wrapper.find('[data-testid="oauth-pool-add"]').exists()).toBe(false)
 })
 it('does not save an incomplete multi-page result', async () => {
  list.mockImplementation(async (page, size) => ({ items: page === 2 ? [] : proxies.slice((page - 1) * size, page * size), total: 212, pages: Math.ceil(212 / size), page }))
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-add"]').trigger('click'); await flushPromises()
  expect(savePool).not.toHaveBeenCalled()
  expect(showError).toHaveBeenCalledWith('autoConfig.oauthPool.saveFailed')
 })
 it('does not retry or overwrite a concurrent config change', async () => {
  savePool.mockRejectedValue({ response: { status: 409 } })
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-add"]').trigger('click'); await flushPromises()
  expect(savePool).toHaveBeenCalledTimes(1)
  expect(showError).toHaveBeenCalledWith('autoConfig.oauthPool.saveFailed')
 })
 it('removes filtered members while preserving unrelated members', async () => {
  getConfig.mockResolvedValue({ static_proxy_ids: [1, 2, 999], revision: 'fresh', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-remove"]').trigger('click'); await flushPromises()
  expect(savePool).toHaveBeenCalledWith([999], 'fresh')
 })
 it('cleans deleted member references only after authoritative per-member checks', async () => {
  route.hash = '#oauth'; getConfig.mockResolvedValue({ static_proxy_ids: [1, 999], revision: 'fresh', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(savePool).toHaveBeenCalledWith([1], 'fresh')
  expect(getById).toHaveBeenCalledWith(1, { signal: expect.any(AbortSignal) })
  expect(getById).toHaveBeenCalledWith(999, { signal: expect.any(AbortSignal) })
 })
 it('preserves a valid member missed by equal-total pagination after delete, rename and create', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [100, 101, 999], revision: 'unchanged-by-proxy-edits', auto_proxy_enabled: true })
  const beforeEdits = proxies.slice(0, 101).map(proxy => ({ ...proxy, name: String(proxy.id).padStart(3, '0') }))
  let catalog = beforeEdits
  const scannedIds: number[] = []
  list.mockImplementation(async (page, size) => {
   // Repeat the interleaving for any later scan, including the former cleanup scan.
   if (page === 1) catalog = beforeEdits
   const items = catalog.slice((page - 1) * size, page * size)
   const total = catalog.length
   scannedIds.push(...items.map(proxy => proxy.id))
   if (page === 1) {
    catalog = [
     { ...catalog[100], name: '000' },
     ...catalog.slice(1, 100),
     { ...proxies[101], name: '102' }
    ]
   }
   return { items, total, pages: Math.ceil(total / size), page }
  })
  getById.mockImplementation(async id => {
   const proxy = catalog.find(proxy => proxy.id === id)
   if (!proxy) throw { status: 404 }
   return proxy
  })
  wrapper = mountView(); await flushPromises()
  expect(scannedIds).toEqual([...Array.from({ length: 100 }, (_, i) => i + 1), 102])
  expect(new Set(scannedIds).size).toBe(101)
  expect(catalog).toHaveLength(101)
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(savePool).toHaveBeenCalledTimes(1)
  expect(savePool).toHaveBeenCalledWith([100, 101], 'unchanged-by-proxy-edits')
  expect(getById).toHaveBeenCalledWith(101, { signal: expect.any(AbortSignal) })
  expect(showError).not.toHaveBeenCalled()
 })
 it('does not label a member omitted from the list as deleted when getById succeeds', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [1, 2], revision: 'fresh' })
  list.mockResolvedValue({ items: [proxies[0]], total: 1, pages: 1 })
  wrapper = mountView(); await flushPromises()
  expect(getById).toHaveBeenCalledWith(2, { signal: expect.any(AbortSignal) })
  expect(wrapper.find('[data-testid="oauth-pool-cleanup"]').exists()).toBe(false)
  expect(savePool).not.toHaveBeenCalled()
 })
 it.each([
  { status: 0, code: 'ERR_NETWORK' },
  { status: 401 },
  { status: 403 },
  { status: 409 },
  { status: 500 },
  { status: 200, code: 404 },
  { status: '404' },
  { response: { status: 404 } },
  { message: 'timeout', code: 'ECONNABORTED' },
  null
 ])('does not save any cleanup after a non-authoritative error: %j', async error => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [999, 1], revision: 'fresh', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  getById.mockClear().mockImplementation(async id => {
   if (id === 999) throw { status: 404 }
   throw error
  })
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(getById.mock.calls.map(([id]) => id)).toEqual([999, 1])
  expect(savePool).not.toHaveBeenCalled()
  expect(showError).toHaveBeenCalledWith('autoConfig.oauthPool.saveFailed')
 })
 it.each([
  { code: 'ERR_CANCELED' },
  { name: 'AbortError' },
  { status: 404, code: 'ERR_CANCELED' }
 ])('does not save a partial cleanup after cancellation: %j', async error => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [999, 1], revision: 'fresh', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  getById.mockImplementation(async id => {
   if (id === 999) throw { status: 404 }
   throw error
  })
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(savePool).not.toHaveBeenCalled()
  expect(showError).not.toHaveBeenCalled()
 })
 it('uses the latest member list and revision for cleanup and never retries a CAS conflict', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [1, 999], revision: 'displayed', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  getConfig.mockResolvedValue({ static_proxy_ids: [1, 2, 999], revision: 'latest', auto_proxy_enabled: true })
  savePool.mockRejectedValue({ status: 409 })
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(getById).toHaveBeenCalledWith(2, { signal: expect.any(AbortSignal) })
  expect(savePool).toHaveBeenCalledTimes(1)
  expect(savePool).toHaveBeenCalledWith([1, 2], 'latest')
  expect(showError).toHaveBeenCalledWith('autoConfig.oauthPool.saveFailed')
 })
 it('rechecks previously missing references and skips saving when they now exist', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [1, 999], revision: 'fresh' })
  wrapper = mountView(); await flushPromises()
  getById.mockImplementation(async id => ({ ...proxies[0], id }))
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(savePool).not.toHaveBeenCalled()
  expect(wrapper.find('[data-testid="oauth-pool-cleanup"]').exists()).toBe(false)
  expect(showError).not.toHaveBeenCalled()
 })
 it('does not clean the last deleted reference while allocation remains enabled', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [999], revision: 'fresh', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(savePool).not.toHaveBeenCalled()
  expect(showError).toHaveBeenCalledWith('autoConfig.oauthPool.emptyEnabled')
 })
 it('allows explicit 404 cleanup to empty a pool when allocation is disabled', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [999], revision: 'fresh', auto_proxy_enabled: false })
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(savePool).toHaveBeenCalledWith([], 'fresh')
  expect(showError).not.toHaveBeenCalled()
 })
 it('bounds cleanup to one in-flight lookup and checks each member only once before saving', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [1, 2, 999], revision: 'fresh' })
  wrapper = mountView(); await flushPromises()
  let finishLookup!: () => void
  getById.mockClear().mockImplementation(id => {
   if (id === 999) return Promise.reject({ status: 404 })
   return new Promise(resolve => { finishLookup = () => resolve(proxies[id - 1]) })
  })
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(getById.mock.calls.map(([id]) => id)).toEqual([1])
  expect(savePool).not.toHaveBeenCalled()
  finishLookup(); await flushPromises()
  expect(getById.mock.calls.map(([id]) => id)).toEqual([1, 2])
  expect(savePool).not.toHaveBeenCalled()
  let checkedAtSave: number[] = []
  savePool.mockImplementation(async ids => {
   checkedAtSave = getById.mock.calls.map(([id]) => id)
   return { static_proxy_ids: ids, revision: 'saved' }
  })
  finishLookup(); await flushPromises()
  expect(checkedAtSave).toEqual([1, 2, 999])
  expect(savePool).toHaveBeenCalledWith([1, 2], 'fresh')
 })
 it('aborts cleanup on unmount without saving or starting later member checks', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [1, 2, 999], revision: 'fresh' })
  wrapper = mountView(); await flushPromises()
  let finishLookup!: () => void
  getById.mockClear().mockImplementation(() => new Promise(resolve => { finishLookup = () => resolve(proxies[0]) }))
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  const signal = getById.mock.calls[0][1].signal as AbortSignal
  wrapper.unmount()
  expect(signal.aborted).toBe(true)
  finishLookup(); await flushPromises()
  expect(getById.mock.calls.map(([id]) => id)).toEqual([1])
  expect(savePool).not.toHaveBeenCalled()
  expect(showError).not.toHaveBeenCalled()
 })
 it('discards a late 404 from a pool load canceled by switching tabs', async () => {
  route.hash = '#oauth'
  getConfig.mockResolvedValue({ static_proxy_ids: [1, 999], revision: 'fresh' })
  let finishLookup!: () => void
  getById.mockImplementation(() => new Promise((_, reject) => { finishLookup = () => reject({ status: 404 }) }))
  wrapper = mountView(); await flushPromises()
  const signal = getById.mock.calls[0][1].signal as AbortSignal
  await wrapper.findAll('button').find(button => button.text() === 'admin.proxies.proxyList')!.trigger('click')
  expect(signal.aborted).toBe(true)
  finishLookup(); await flushPromises()
  expect(wrapper.find('[data-testid="oauth-pool-cleanup"]').exists()).toBe(false)
  expect(savePool).not.toHaveBeenCalled()
  expect(showError).not.toHaveBeenCalled()
 })
 it('keeps the last member while allocation remains enabled', async () => {
  getConfig.mockResolvedValue({ static_proxy_ids: [1], revision: 'fresh', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-remove"]').trigger('click'); await flushPromises()
  expect(savePool).not.toHaveBeenCalled()
  expect(showError).toHaveBeenCalledWith('autoConfig.oauthPool.emptyEnabled')
 })
})
