import * as magpie from '@/utils/magpieImport'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { ApiKey, Group } from '@/types'
import ConnectHubView from '../ConnectHubView.vue'
import ConnectCreateKeyModal from '@/components/connect/ConnectCreateKeyModal.vue'
import UseKeyModal from '@/components/keys/UseKeyModal.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  groups: vi.fn(),
  getById: vi.fn(),
  settings: vi.fn(),
  auth: { user: { id: 41 } as { id: number } | null, isAdmin: false }
}))

vi.mock('@/api/groups', () => ({ userGroupsAPI: { getAvailable: mocks.groups } }))
vi.mock('@/api/keys', () => ({ keysAPI: { list: mocks.list, getById: mocks.getById } }))
vi.mock('@/api/auth', () => ({ authAPI: { getPublicSettings: mocks.settings } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => mocks.auth }))
vi.mock('vue-i18n', async (original) => ({
  ...(await original<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh' } })
}))

enableAutoUnmount(afterEach)

const key = (id: number, platform = 'anthropic', rest = {}): ApiKey =>
  ({
    id,
    name: `Fictional Key ${id}`,
    key: `fixture-only-${id}`,
    user_id: 41,
    status: 'active',
    group: { id: 1, name: 'Fictional group', platform, status: 'active' } as Group,
    group_id: 1,
    quota: 0,
    quota_used: 0,
    expires_at: null,
    ...rest
  }) as ApiKey

const result = (items: ApiKey[], total = items.length) => ({ items, total })

async function render(url = '/connect', pinia = createPinia()) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/connect', component: ConnectHubView },
      { path: '/keys', component: { template: '<div />' } }
    ]
  })
  await router.push(url)
  await router.isReady()
  const wrapper = mount(ConnectHubView, {
    global: {
      plugins: [pinia, router],
      stubs: { AppLayout: { template: '<main><slot /></main>' }, UseKeyModal: true, ConnectCreateKeyModal: true }
    }
  })
  await flushPromises()
  return { wrapper, router, pinia }
}

const pickClient = async (wrapper: Awaited<ReturnType<typeof render>>['wrapper'], id: string) => {
  await wrapper.get(`[data-testid="connect-agent-card-${id}"]`).trigger('click')
}

beforeEach(() => {
  localStorage.clear()
  vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline-test')))
  mocks.auth = reactive({ user: { id: 41 }, isAdmin: false })
  mocks.list.mockReset().mockResolvedValue(result([key(1), key(2, 'openai'), key(3, 'gemini')]))
  mocks.groups.mockReset().mockResolvedValue([])
  mocks.getById.mockReset()
  mocks.settings.mockReset().mockResolvedValue({
    api_base_url: 'https://gateway.example.invalid',
    site_name: 'Fictional site',
    hide_ccs_import_button: false
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('Connection hub (two-step redesign + native Key API security)', () => {
  it('defaults to Codex, keeps all 3 desktop clients, and never leaks secrets into the DOM', async () => {
    const { wrapper } = await render()
    expect(wrapper.html()).not.toContain('fixture-only')
    expect(wrapper.get('[data-testid="connect-agent-card-codex"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('[data-testid="connect-agent-card-claude"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="connect-agent-card-antigravity"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="import-method-grid"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="connect-import-magpie"]').attributes('disabled')).toBeDefined()

    await wrapper.get('select#connect-key').setValue('2')
    await wrapper.get('[data-testid="connect-manual"]').trigger('click')
    expect(wrapper.getComponent(UseKeyModal).props()).toMatchObject({
      apiKey: 'fixture-only-2',
      platform: 'openai',
      initialClient: 'codex',
      baseUrl: 'https://gateway.example.invalid'
    })

    // Switching Step 1 client keeps the chosen Key selected for Magpie / CC Switch
    await pickClient(wrapper, 'antigravity')
    expect(wrapper.findComponent(UseKeyModal).exists()).toBe(false)
    expect((wrapper.get('select#connect-key').element as HTMLSelectElement).value).toBe('2')
  })

  it('disables inactive, expired, exhausted, and ungrouped keys while allowing active keys from any platform', async () => {
    mocks.list.mockResolvedValue(
      result([
        key(1, 'openai'),
        key(2, 'anthropic', { status: 'inactive' }),
        key(3, 'anthropic', { expires_at: '2000-01-01T00:00:00Z' }),
        key(4, 'anthropic', { quota: 1, quota_used: 1 }),
        key(5, 'anthropic', { group: undefined })
      ])
    )
    const { wrapper } = await render()
    const options = wrapper.findAll('option').slice(1)
    expect(options[0].attributes('disabled')).toBeUndefined()
    for (const option of options.slice(1)) {
      expect(option.attributes('disabled')).toBeDefined()
    }
  })

  it('keeps a newly created Key selected even when outside page one (source #865)', async () => {
    mocks.getById.mockResolvedValue(key(99, 'gemini'))
    const { wrapper } = await render('/connect?key=99')
    expect(mocks.getById).toHaveBeenCalledWith(99)
    expect((wrapper.get('select#connect-key').element as HTMLSelectElement).value).toBe('99')
    expect(wrapper.get('[data-testid="connect-agent-card-antigravity"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.html()).not.toContain('fixture-only')
  })

  it('imports into Magpie and CC Switch only on explicit click and clears help on key change', async () => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    const { wrapper } = await render()
    await wrapper.get('select#connect-key').setValue('2')
    expect(open).not.toHaveBeenCalled()

    await wrapper.get('[data-testid="connect-import-magpie"]').trigger('click')
    const magpieUrl = new URL(String(open.mock.calls[0][0]))
    expect(magpieUrl.protocol).toBe('magpie:')
    expect(magpieUrl.searchParams.get('key')).toBe('fixture-only-2')
    expect(wrapper.find('[data-testid="connect-import-magpie-help"]').exists()).toBe(true)

    await wrapper.get('[data-testid="connect-method-ccswitch"]').trigger('click')
    await wrapper.get('[data-testid="connect-import"]').trigger('click')
    const ccsUrl = new URL(String(open.mock.calls[1][0]))
    expect(ccsUrl.protocol).toBe('ccswitch:')
    expect(ccsUrl.searchParams.get('apiKey')).toBe('fixture-only-2')
    expect(ccsUrl.searchParams.get('app')).toBe('codex')
    expect(wrapper.find('[data-testid="connect-import-help"]').exists()).toBe(true)

    await wrapper.get('select#connect-key').setValue('1')
    expect(wrapper.find('[data-testid="connect-import-help"]').exists()).toBe(false)
  })


  it('offers CC Switch for incompatible groups on a dedicated base', async () => {
    mocks.settings.mockResolvedValue({ api_base_url: 'https://gateway.example.invalid/antigravity' })
    mocks.list.mockResolvedValue(result([key(2, 'openai', { group_ids: [1, 2] })]))
    mocks.groups.mockResolvedValue([{ id: 2, platform: 'antigravity' }])
    const { wrapper } = await render()
    await wrapper.get('select#connect-key').setValue('2')
    expect(wrapper.text()).toMatch(/connectHub.magpie.(unsupportedGroup|incompatibleGroups)/)
    expect(wrapper.find('[data-testid="connect-import-magpie"]').exists()).toBe(false)
    await wrapper.findAll('button').find(b => b.text() === 'connectHub.magpie.switchToCcs')!.trigger('click')
    expect(wrapper.find('[data-testid="connect-import"]').exists()).toBe(true)
  })

  it('refreshes missing groups for newly created keys', async () => {
    const build = vi.spyOn(magpie, 'buildMagpieImportLink')
    const { wrapper } = await render()
    mocks.groups.mockResolvedValue([{ id: 2, platform: 'gemini' }])
    wrapper.getComponent(ConnectCreateKeyModal).vm.$emit('created', key(108, 'openai', { group_ids: [1, 2] }))
    await flushPromises()
    expect(mocks.groups).toHaveBeenCalledTimes(2)
    expect(build).toHaveBeenCalledWith(expect.objectContaining({ groups: [{ id: 2, platform: 'gemini' }] }))
  })

  it('keeps the newly created key when an older list finishes late', async () => {
    let finish!: (value: ReturnType<typeof result>) => void
    mocks.list.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const { wrapper } = await render()
    const created = key(108, 'openai')
    mocks.getById.mockResolvedValue(created)
    mocks.groups.mockResolvedValue([{ id: 2, platform: 'antigravity' }])
    wrapper.getComponent(ConnectCreateKeyModal).vm.$emit('created', created)
    await flushPromises()
    finish(result([key(1)]))
    await flushPromises()
    expect((wrapper.get('select#connect-key').element as HTMLSelectElement).value).toBe('108')
    expect(wrapper.get('[data-testid="connect-import-magpie"]').attributes('disabled')).toBeUndefined()
  })

  it('discards a pending group refresh when the owner changes', async () => {
    const { wrapper } = await render()
    let finish!: (groups: Group[]) => void
    mocks.groups.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    wrapper.getComponent(ConnectCreateKeyModal).vm.$emit('created', key(108, 'openai', { group_ids: [1, 2] }))
    mocks.auth.user = { id: 42 }
    await flushPromises()
    finish([{ id: 2, platform: 'antigravity' } as Group])
    await flushPromises()
    expect(wrapper.text()).not.toContain('Fictional Key 108')
    expect(wrapper.html()).not.toContain('fixture-only')
  })

  it('honors the public CC Switch visibility setting (source SEC-11)', async () => {
    mocks.settings.mockResolvedValue({ hide_ccs_import_button: true })
    const { wrapper } = await render()
    expect(wrapper.find('[data-testid="connect-method-magpie"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="connect-method-ccswitch"]').exists()).toBe(false)
    expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).includes("cc-switch"))).toBe(false)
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
    await wrapper.findAll('button').find((button) => button.text() === 'connectHub.next')!.trigger('click')
    await flushPromises()
    expect(mocks.list.mock.lastCall?.slice(0, 3)).toEqual([2, 20, { search: '' }])
    await wrapper.get('#connect-search').setValue('team')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.list.mock.lastCall?.slice(0, 3)).toEqual([1, 20, { search: 'team' }])
  })

  it('ignores stale key responses after account changes (source SEC-5)', async () => {
    let resolveOld!: (value: unknown) => void
    mocks.list.mockReturnValueOnce(new Promise((resolve) => { resolveOld = resolve }))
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
    mocks.list.mockReturnValueOnce(new Promise((resolve) => { resolveOld = resolve }))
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

  it('opens an inline create-key dialog without leaving /connect and auto-selects the created Key', async () => {
    const { wrapper, router } = await render()
    const created = key(108, 'openai', { name: 'New Inline Key' })
    expect(wrapper.getComponent(ConnectCreateKeyModal).props('show')).toBe(false)

    await wrapper.get('[data-testid="connect-create"]').trigger('click')
    expect(router.currentRoute.value.path).toBe('/connect')
    expect(wrapper.getComponent(ConnectCreateKeyModal).props('show')).toBe(true)

    wrapper.getComponent(ConnectCreateKeyModal).vm.$emit('created', created)
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/connect')
    expect((wrapper.get('select#connect-key').element as HTMLSelectElement).value).toBe('108')
    expect(wrapper.html()).not.toContain('fixture-only')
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
