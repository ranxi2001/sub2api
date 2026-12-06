import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { shallowMount, flushPromises, type VueWrapper } from '@vue/test-utils'
import ProxiesView from '../ProxiesView.vue'
const { route, list, getConfig, savePool, showError } = vi.hoisted(() => ({ route: { hash: '' }, list: vi.fn(), getConfig: vi.fn(), savePool: vi.fn(), showError: vi.fn() }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('@/api/admin', () => ({ adminAPI: { proxies: { list, getAllWithCount: vi.fn().mockResolvedValue([]) } } }))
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
})
afterEach(() => wrapper?.unmount())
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
 it('cleans deleted member references only after loading the entire list', async () => {
  route.hash = '#oauth'; getConfig.mockResolvedValue({ static_proxy_ids: [1, 999], revision: 'fresh', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-cleanup"]').trigger('click'); await flushPromises()
  expect(savePool).toHaveBeenCalledWith([1], 'fresh')
 })
 it('keeps the last member while allocation remains enabled', async () => {
  getConfig.mockResolvedValue({ static_proxy_ids: [1], revision: 'fresh', auto_proxy_enabled: true })
  wrapper = mountView(); await flushPromises()
  await wrapper.get('[data-testid="oauth-pool-remove"]').trigger('click'); await flushPromises()
  expect(savePool).not.toHaveBeenCalled()
  expect(showError).toHaveBeenCalledWith('autoConfig.oauthPool.emptyEnabled')
 })
})
