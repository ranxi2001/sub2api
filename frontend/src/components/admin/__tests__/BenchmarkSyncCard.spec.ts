import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en/priceCatalog'
import enCommon from '@/i18n/locales/en/common'
import BenchmarkSyncCard from '../BenchmarkSyncCard.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { BenchmarkSyncStatus } from '@/api/admin/priceCatalog'

const api = vi.hoisted(() => ({
  getBenchmarks: vi.fn(),
  configureBenchmarks: vi.fn(),
  syncBenchmarks: vi.fn(),
}))
vi.mock('@/api/admin/priceCatalog', () => ({ priceCatalogAPI: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))

const baseStatus: BenchmarkSyncStatus = {
  revision: 0,
  source_kind: '',
  url: '',
  has_api_key: false,
  check_minutes: 0,
  using_bundled: true,
  active_source: { name: 'Artificial Analysis', url: 'https://artificialanalysis.ai', version: '4.3', updated: '2026-10-20' },
  model_count: 550,
  bundled_count: 550,
  snapshot_hash: '',
  last_checked_at: null,
  last_synced_at: null,
  last_result: '',
  presets: {
    artificial_analysis_free: 'https://artificialanalysis.ai/api/v2/language/models/free',
    artificial_analysis_pro: 'https://artificialanalysis.ai/api/v2/language/models',
    newapi_model_kb: 'https://raw.githubusercontent.com/shirosoralumie648/newapi-model-kb/main/models.json',
  },
}

function testI18n() {
  return createI18n({ legacy: false, locale: 'en', messages: { en: { priceCatalog: en, common: enCommon } } })
}

function mountCard(stubBadge = true) {
  return mount(BenchmarkSyncCard, {
    global: {
      plugins: [createPinia(), testI18n()],
      stubs: {
        ...(stubBadge ? { NewFeatureBadge: true } : {}),
        BaseDialog: { props: ['show', 'title'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
      },
    },
  })
}

describe('BenchmarkSyncCard', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
  })

  afterEach(() => {
    localStorage.clear()
  })

  it('configures Artificial Analysis source, syncs updates, and resets to bundled', async () => {
    api.getBenchmarks.mockResolvedValue({ ...baseStatus })
    const configured: BenchmarkSyncStatus = {
      ...baseStatus,
      revision: 1,
      source_kind: 'artificial_analysis',
      url: baseStatus.presets.artificial_analysis_free,
      has_api_key: true,
      check_minutes: 1440,
    }
    const synced: BenchmarkSyncStatus = {
      ...configured,
      revision: 2,
      using_bundled: false,
      active_source: { ...baseStatus.active_source, version: '5', updated: '2026-12-29' },
      model_count: 612,
      snapshot_hash: 'abc123',
      last_checked_at: '2026-12-29T06:00:00Z',
      last_synced_at: '2026-12-29T06:00:00Z',
      last_result: 'OK · 612 models',
    }
    api.configureBenchmarks.mockResolvedValueOnce(configured).mockResolvedValueOnce({ ...baseStatus, revision: 3 })
    api.syncBenchmarks.mockResolvedValueOnce(synced)

    const wrapper = mountCard()
    await flushPromises()
    expect(wrapper.get('[data-testid="benchmark-mode-badge"]').text()).toBe(en.benchmarks.bundledBadge)
    expect(wrapper.get('[data-testid="benchmark-sync-btn"]').attributes('disabled')).toBeDefined()

    await wrapper.get('[data-testid="benchmark-configure-btn"]').trigger('click')
    await wrapper.get('[data-testid="benchmark-preset"]').setValue('aa_free')
    await wrapper.get('[data-testid="benchmark-api-key"]').setValue('aa-demo-key')
    await wrapper.get('[data-testid="benchmark-interval"]').setValue('1440')
    await wrapper.get('[data-testid="benchmark-save-btn"]').trigger('click')
    await flushPromises()

    expect(api.configureBenchmarks).toHaveBeenCalledWith({
      revision: 0,
      source_kind: 'artificial_analysis',
      url: baseStatus.presets.artificial_analysis_free,
      api_key: 'aa-demo-key',
      clear_api_key: undefined,
      check_minutes: 1440,
    })

    const syncBtn = wrapper.get('[data-testid="benchmark-sync-btn"]')
    expect(syncBtn.attributes('disabled')).toBeUndefined()
    await syncBtn.trigger('click')
    await flushPromises()

    expect(api.syncBenchmarks).toHaveBeenCalledWith(1)
    expect(wrapper.get('[data-testid="benchmark-mode-badge"]').text()).toBe(en.benchmarks.syncedBadge)
    expect(wrapper.text()).toContain('Artificial Analysis · 5 · 2026-12-29')
    expect(wrapper.emitted('updated')).toHaveLength(2)

    await wrapper.get('[data-testid="benchmark-configure-btn"]').trigger('click')
    await wrapper.get('[data-testid="benchmark-reset-btn"]').trigger('click')
    await flushPromises()
    expect(api.configureBenchmarks).toHaveBeenLastCalledWith({
      revision: 2,
      source_kind: '',
      url: '',
      check_minutes: 0,
      reset_to_bundled: true,
    })
    expect(wrapper.get('[data-testid="benchmark-mode-badge"]').text()).toBe(en.benchmarks.bundledBadge)
    wrapper.unmount()
  })

  it('tracks NewFeatureBadge dismissal across card and dialog entries (A->B->C regression)', async () => {
    api.getBenchmarks.mockResolvedValue({ ...baseStatus })
    const { priceRules, benchmarkSync, customUpstream } = NEW_FEATURE_NOTICES
    localStorage.setItem('sub2api:new-feature-notices:v1:1', JSON.stringify([priceRules]))

    const wrapper = mountCard(false)
    await flushPromises()
    await wrapper.get('[data-testid="benchmark-configure-btn"]').trigger('click')

    const badges = (id: string) =>
      wrapper.findAllComponents(NewFeatureBadge).filter(item => item.props('noticeId') === id).flatMap(item => item.findAll('button'))

    // A (priceRules) dismissed; B (benchmarkSync) visible at both entrypoints.
    expect(badges(benchmarkSync)).toHaveLength(2)
    await badges(benchmarkSync)[0].trigger('click')
    expect(badges(benchmarkSync)).toHaveLength(0)
    wrapper.unmount()

    // Reload keeps A and B hidden while future C (customUpstream) still shows.
    const reloaded = mountCard(false)
    await flushPromises()
    await reloaded.get('[data-testid="benchmark-configure-btn"]').trigger('click')
    const reloadedB = reloaded.findAllComponents(NewFeatureBadge).filter(item => item.props('noticeId') === benchmarkSync).flatMap(item => item.findAll('button'))
    expect(reloadedB).toHaveLength(0)
    const futureC = mount(NewFeatureBadge, { props: { noticeId: customUpstream, userId: 1 }, global: { plugins: [createPinia(), testI18n()] } })
    expect(futureC.find('button').exists()).toBe(true)
    const oldA = mount(NewFeatureBadge, { props: { noticeId: priceRules, userId: 1 }, global: { plugins: [createPinia(), testI18n()] } })
    expect(oldA.find('button').exists()).toBe(false)
    reloaded.unmount()
    futureC.unmount()
    oldA.unmount()
  })
})
