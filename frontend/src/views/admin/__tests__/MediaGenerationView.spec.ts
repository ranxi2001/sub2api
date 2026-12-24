import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import MediaGenerationView from '../MediaGenerationView.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import type { AccountListItem, AdminGroup } from '@/types'
import type { ChannelModelPricing } from '@/api/admin/channels'

const api = vi.hoisted(() => ({
  accounts: { list: vi.fn(), getById: vi.fn() },
  groups: { getAllIncludingInactive: vi.fn(), getById: vi.fn(), update: vi.fn() },
  channels: { list: vi.fn(), getById: vi.fn(), update: vi.fn() },
  proxies: { getAll: vi.fn(), getAllWithCount: vi.fn() }
}))
vi.mock('@/api/admin', () => ({ adminAPI: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 7 } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/account/CreateAccountModal.vue', () => ({ default: { props: ['show', 'mediaKind'], template: '<div v-if="show" data-testid="create-account" :data-kind="mediaKind" />' } }))
vi.mock('@/components/account/EditAccountModal.vue', () => ({ default: { props: ['show'], template: '<div v-if="show" data-testid="edit-account" />' } }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: { props: ['show'], template: '<div v-if="show"><slot /></div>' } }))

const pricing = { platform: 'openai', models: ['seedance-2.5'], billing_mode: 'video', per_request_price: 0.3, intervals: [] } as unknown as ChannelModelPricing
const fixtureGroup = { id: 1, name: 'Fixture media', platform: 'openai', updated_at: '2026-01-01', model_pricing: [pricing] } as unknown as AdminGroup
const videoAccount = { id: 2, name: 'Fixture video', platform: 'openai', status: 'inactive', schedulable: false, group_ids: [1], credentials: { openai_capabilities: ['videos'] } } as unknown as AccountListItem

async function render(query = '') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/media-generation', component: MediaGenerationView }] })
  await router.push('/admin/media-generation' + query)
  const pinia = createPinia()
  setActivePinia(pinia)
  const wrapper = mount(MediaGenerationView, { global: { plugins: [pinia, router] } })
  await flushPromises()
  return { wrapper, router, pinia }
}

beforeEach(() => {
  vi.resetAllMocks()
  localStorage.clear()
  api.accounts.list.mockResolvedValue({ items: [videoAccount], total: 1 })
  api.groups.getAllIncludingInactive.mockResolvedValue([fixtureGroup])
  api.groups.getById.mockImplementation(async () => JSON.parse(JSON.stringify(fixtureGroup)))
  api.channels.list.mockResolvedValue({ items: [], total: 0 })
  api.proxies.getAll.mockResolvedValue([])
  api.proxies.getAllWithCount.mockResolvedValue([])
})

describe('media workspace', () => {
  it('loads later pages and includes inactive accounts while filtering media type locally', async () => {
    api.accounts.list.mockResolvedValueOnce({ items: [{ ...videoAccount, id: 1, name: 'Text fixture', credentials: {} }], total: 2 })
      .mockResolvedValueOnce({ items: [videoAccount], total: 2 })
    const { wrapper } = await render()
    expect(wrapper.text()).toContain('Fixture video')
    expect(wrapper.text()).not.toContain('Text fixture')
    expect(api.accounts.list).toHaveBeenCalledTimes(2)
    expect(api.accounts.list.mock.calls[0][2]).toMatchObject({ lite: 'true', include_scheduler_score: 'false' })
    await wrapper.get('[data-testid="media-kind"]').setValue('image')
    expect(wrapper.text()).not.toContain('Fixture video')
    wrapper.unmount()
  })
  it('opens image/video account creation with the selected media context', async () => {
    const { wrapper } = await render()
    await wrapper.get('[data-testid="create-video-account"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="create-account"]').attributes('data-kind')).toBe('video')
    expect(api.proxies.getAllWithCount).toHaveBeenCalledOnce()
    wrapper.unmount()
  })
  it('preserves the selected section in navigation and exposes group editing links', async () => {
    const { wrapper, router } = await render('?panel=groups')
    expect(wrapper.find('a[href="/admin/groups?edit=1"]').exists()).toBe(true)
    await wrapper.get('[data-testid="media-tab-pricing"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.panel).toBe('pricing')
    expect(wrapper.text()).toContain('mediaGeneration.modes.video')
    wrapper.unmount()
  })
  it('shows a failed inventory read instead of an empty successful snapshot', async () => {
    api.channels.list.mockRejectedValueOnce(new Error('offline'))
    const { wrapper } = await render()
    expect(wrapper.get('[role="alert"]').text()).toBe('mediaGeneration.loadFailed')
    expect(wrapper.text()).not.toContain('mediaGeneration.snapshot')
    wrapper.unmount()
  })
  it('requires reload after a price write becomes uncertain and does not retry', async () => {
    api.groups.update.mockRejectedValueOnce(new Error('timeout after write'))
    const { wrapper } = await render('?panel=pricing')
    const edit = wrapper.findAll('button').find(b => b.text() === 'common.edit')
    expect(edit).toBeDefined()
    await edit!.trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="media-price-input"]').setValue('0.4')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.groups.update).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('mediaGeneration.writeUncertain')
    await wrapper.get('form').trigger('submit')
    expect(api.groups.update).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
  it('refuses a price update if configuration changed after opening the editor', async () => {
    const { wrapper } = await render('?panel=pricing')
    await wrapper.findAll('button').find(b => b.text() === 'common.edit')!.trigger('click')
    await flushPromises()
    api.groups.getById.mockResolvedValueOnce({ ...fixtureGroup, updated_at: '2026-01-02' })
    await wrapper.get('[data-testid="media-price-input"]').setValue('0.4')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.groups.update).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('mediaGeneration.priceChanged')
    wrapper.unmount()
  })
})

describe('media feature notice', () => {
  it('shares dismissal across entries, persists it, and leaves other notice IDs independent', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const store = useNewFeatureNoticeStore()
    store.loadUser(7)
    store.dismiss(7, 'fixture-old-feature')
    const Pair = defineComponent({
      components: { NewFeatureBadge },
      setup: () => ({ id: NEW_FEATURE_NOTICES.mediaGeneration }),
      template: '<div><NewFeatureBadge notice-id="fixture-old-feature" :user-id="7" /><NewFeatureBadge :notice-id="id" :user-id="7" /><NewFeatureBadge :notice-id="id" :user-id="7" /><NewFeatureBadge notice-id="fixture-future-feature" :user-id="7" /></div>'
    })
    const wrapper = mount(Pair, { global: { plugins: [pinia] } })
    expect(wrapper.findAll('[data-testid="new-feature-badge"]')).toHaveLength(3)
    await wrapper.get('[data-testid="new-feature-badge"]').trigger('click')
    expect(wrapper.findAll('[data-testid="new-feature-badge"]')).toHaveLength(1)
    wrapper.unmount()
    const reloaded = mount(Pair, { global: { plugins: [createPinia()] } })
    expect(reloaded.findAll('[data-testid="new-feature-badge"]')).toHaveLength(1)
    reloaded.unmount()
  })
})
