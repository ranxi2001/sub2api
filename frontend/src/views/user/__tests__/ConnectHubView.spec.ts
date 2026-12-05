import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { ApiKey, Group } from '@/types'
import ConnectHubView from '../ConnectHubView.vue'
import UseKeyModal from '@/components/keys/UseKeyModal.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'

const mocks = vi.hoisted(() => ({ list: vi.fn(), getById: vi.fn(), settings: vi.fn(), auth: { user: { id: 41 } as { id: number } | null, isAdmin: false } }))
vi.mock('@/api/keys', () => ({ keysAPI: { list: mocks.list, getById: mocks.getById } }))
vi.mock('@/api/auth', () => ({ authAPI: { getPublicSettings: mocks.settings } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => mocks.auth }))
vi.mock('vue-i18n', async (original) => ({ ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
const key = (id: number, platform = 'anthropic', rest = {}): ApiKey => ({
  id, name: `Fictional Key ${id}`, key: `fixture-only-${id}`, user_id: 41,
  status: 'active', group: { id: 1, name: 'Fictional group', platform, status: 'active' } as Group,
  group_id: 1, quota: 0, quota_used: 0, expires_at: null, ...rest
} as ApiKey)
const result = (items: ApiKey[], total = items.length) => ({ items, total })
async function render(url = '/connect', pinia = createPinia()) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/connect', component: ConnectHubView }, { path: '/keys', component: { template: '<div />' } }] })
  await router.push(url)
  await router.isReady()
  const wrapper = mount(ConnectHubView, { global: { plugins: [pinia, router], stubs: { AppLayout: { template: '<main><slot /></main>' }, UseKeyModal: true } } })
  await flushPromises()
  return { wrapper, router, pinia }
}
const pickClient = async (wrapper: Awaited<ReturnType<typeof render>>['wrapper'], id: string) => {
  await wrapper.get(`[data-testid="connect-agent-card-${id}"]`).trigger('click')
}
beforeEach(() => {
  localStorage.clear()
  mocks.auth = reactive({ user: { id: 41 }, isAdmin: false })
  mocks.list.mockReset().mockResolvedValue(result([key(1), key(2, 'openai'), key(3, 'gemini')]))
  mocks.getById.mockReset()
  mocks.settings.mockReset().mockResolvedValue({ api_base_url: 'https://gateway.example.invalid', site_name: 'Fictional site', hide_ccs_import_button: false })
})
afterEach(() => vi.restoreAllMocks())
describe('Connection hub (upstream SEC-3/5/11 scenarios adapted to native Key API)', () => {
  it('selects native configuration for the chosen client without exposing secrets in the page', async () => {
    const { wrapper } = await render()
    expect(wrapper.html()).not.toContain('fixture-only')
    await pickClient(wrapper, 'codex')
    await wrapper.get('select#connect-key').setValue('2')
    await wrapper.get('[data-testid="connect-manual"]').trigger('click')
    expect(wrapper.getComponent(UseKeyModal).props()).toMatchObject({ apiKey: 'fixture-only-2', platform: 'openai', initialClient: 'codex', baseUrl: 'https://gateway.example.invalid' })
    await pickClient(wrapper, 'gemini')
    expect(wrapper.findComponent(UseKeyModal).exists()).toBe(false)
    expect(wrapper.find('[data-testid="connect-manual"]').exists()).toBe(false)
  })
  it('disables unavailable keys and incompatible protocols', async () => {
    mocks.list.mockResolvedValue(result([key(1, 'openai'), key(2, 'anthropic', { status: 'inactive' }), key(3, 'anthropic', { expires_at: '2000-01-01T00:00:00Z' }), key(4, 'anthropic', { quota: 1, quota_used: 1 }), key(5, 'anthropic', { group: undefined })]))
    const { wrapper } = await render()
    for (const option of wrapper.findAll('option').slice(1)) expect(option.attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="connect-manual"]').exists()).toBe(false)
  })
  it('allows Claude only when the OpenAI group enables Messages dispatch', async () => {
    mocks.list.mockResolvedValue(result([key(1, 'openai', { group: { id: 1, name: 'Dispatch', platform: 'openai', status: 'active', allow_messages_dispatch: true } })]))
    const { wrapper } = await render()
    await wrapper.get('select#connect-key').setValue('1')
    await wrapper.get('[data-testid="connect-manual"]').trigger('click')
    expect(wrapper.getComponent(UseKeyModal).props('allowMessagesDispatch')).toBe(true)
  })
  it('keeps a newly created Key selected even when outside page one (source #865)', async () => {
    mocks.getById.mockResolvedValue(key(99, 'openai'))
    const { wrapper } = await render('/connect?key=99')
    expect(mocks.getById).toHaveBeenCalledWith(99)
    expect(wrapper.get('select').element.value).toBe('99')
    expect(wrapper.get('[data-testid="connect-agent-card-codex"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.html()).not.toContain('fixture-only')
  })
  it('imports only on an explicit click and clears help on key changes (source SEC-3)', async () => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    const { wrapper } = await render()
    await pickClient(wrapper, 'ccswitch')
    await wrapper.get('select#connect-key').setValue('2')
    expect(open).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="connect-import"]').trigger('click')
    const url = new URL(String(open.mock.calls[0][0]))
    expect(url.protocol).toBe('ccswitch:')
    expect(url.searchParams.get('apiKey')).toBe('fixture-only-2')
    expect(url.searchParams.get('app')).toBe('codex')
    expect(wrapper.find('[data-testid="connect-import-help"]').exists()).toBe(true)
    await wrapper.get('select#connect-key').setValue('1')
    expect(wrapper.find('[data-testid="connect-import-help"]').exists()).toBe(false)
  })
  it('honors the public CC Switch visibility setting (source SEC-11)', async () => {
    mocks.settings.mockResolvedValue({ hide_ccs_import_button: true })
    const { wrapper } = await render()
    expect(wrapper.find('[data-testid="connect-agent-card-ccswitch"]').exists()).toBe(false)
  })
  it('shows a retryable error and does not enable stale configuration', async () => {
    mocks.list.mockRejectedValueOnce(Error('offline'))
    const { wrapper } = await render()
    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.findAll('option')).toHaveLength(4)
  })
  it('paginates and submits searches rather than fetching all customer Keys', async () => {
    mocks.list.mockResolvedValue(result([key(1)], 45))
    const { wrapper } = await render()
    await wrapper.findAll('button').find(button => button.text() === 'connectHub.next')!.trigger('click')
    await flushPromises()
    expect(mocks.list.mock.lastCall?.slice(0, 3)).toEqual([2, 20, { search: '' }])
    await wrapper.get('#connect-search').setValue('team')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.list.mock.lastCall?.slice(0, 3)).toEqual([1, 20, { search: 'team' }])
  })
  it('ignores stale key responses after account changes (source SEC-5)', async () => {
    let resolveOld!: (value: unknown) => void
    mocks.list.mockReturnValueOnce(new Promise(resolve => { resolveOld = resolve }))
    const { wrapper } = await render()
    mocks.list.mockResolvedValueOnce(result([key(20)]))
    mocks.auth.user = { id: 42 }
    await flushPromises()
    resolveOld(result([key(1)]))
    await flushPromises()
    expect(wrapper.text()).toContain('Fictional Key 20')
    expect(wrapper.text()).not.toContain('Fictional Key 1')
    mocks.auth.user = null
    await flushPromises()
    expect(wrapper.text()).not.toContain('Fictional Key 20')
  })
  it('does not start a returned-Key lookup after the owning account logs out', async () => {
    let resolveOld!: (value: unknown) => void
    mocks.list.mockReturnValueOnce(new Promise(resolve => { resolveOld = resolve }))
    const { wrapper } = await render('/connect?key=99')
    mocks.auth.user = null
    await flushPromises()
    resolveOld(result([key(1)]))
    await flushPromises()
    expect(mocks.getById).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="connect-manual"]').exists()).toBe(false)
    await wrapper.get('form').trigger('submit')
    expect(mocks.list).toHaveBeenCalledTimes(1)
  })

  it('links to the existing create form with a fixed return target', async () => {
    const { wrapper } = await render()
    expect(wrapper.get('[data-testid="connect-create"]').attributes('href')).toBe('/keys?create=1&returnTo=connect')
  })
  it('persists administrator notice dismissal without hiding future announcements', async () => {
    mocks.auth.isAdmin = true
    const pinia = createPinia()
    const notices = useNewFeatureNoticeStore(pinia)
    notices.dismiss(41, NEW_FEATURE_NOTICES.apiKeyModelPolicy)
    const { wrapper } = await render('/connect', pinia)
    expect(wrapper.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
    await wrapper.get('[data-testid="new-feature-badge"]').trigger('click')
    expect(wrapper.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    wrapper.unmount()
    const next = await render('/connect', createPinia())
    expect(next.wrapper.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    const reloaded = useNewFeatureNoticeStore(next.pinia)
    expect(reloaded.isDismissed(41, NEW_FEATURE_NOTICES.apiKeyModelPolicy)).toBe(true)
    expect(reloaded.isDismissed(41, 'future-connect-feature')).toBe(false)
    expect(reloaded.isDismissed(42, NEW_FEATURE_NOTICES.connectHub)).toBe(false)
  })
})
