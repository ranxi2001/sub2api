import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick, reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SmartOpsNav from '../SmartOpsNav.vue'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { PAOFU_OPS_MENU_ITEMS } from '@/constants/smartOpsMenu'
import type { User } from '@/types'

const authFixture = vi.hoisted(() => ({ store: null as any }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => authFixture.store }))
const adminSubsiteApi = vi.hoisted(() => ({ get: vi.fn().mockResolvedValue({ data: { count: 0 } }) }))
vi.mock('@/api/client', () => ({ apiClient: adminSubsiteApi }))

const smartOpsPaths = ['/admin/lottery', '/admin/auto-config', '/admin/priority-scheduling',
  '/admin/qqbot/overview', '/admin/channel-config', '/admin/profit-operations', '/admin/account-quality', '/admin/controlled-experiments', '/admin/token-guard-v2', '/admin/pelican-tests', '/admin/group-cache-tests']
const adminTabs = ['/admin/ai-ops', '/admin/usage-discount', '/admin/load-balancer', '/admin/collaboration', '/admin/oauth-apps']

async function mountAt(path: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [...smartOpsPaths, '/admin/request-captures', ...adminTabs, ...PAOFU_OPS_MENU_ITEMS.map(item => item.path)].map(route => ({ path: route, component: { template: '<div />' } }))
  })
  await router.push(path)
  await router.isReady()
  const i18n = createI18n({ legacy: false, locale: 'zh', missingWarn: false, fallbackWarn: false, messages: { zh: {} } })
  return mount(SmartOpsNav, { global: { plugins: [router, i18n] } })
}

const hrefs = (wrapper: Awaited<ReturnType<typeof mountAt>>) => wrapper.findAll('a').map(link => link.attributes('href'))

describe('SmartOpsNav', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
    authFixture.store = reactive({ user: { id: 41, role: 'admin' } as User, isAdmin: true, isSimpleMode: false })
  })

  it('shares the supplier notice across all three opt-in tabs', async () => {
    const wrapper = await mountAt('/admin/account-quality')
    expect(hrefs(wrapper)).not.toContain('/admin/suppliers')
    useAdminSettingsStore().paofuOpsEnabled = true
    await nextTick()
    const selector = 'a[href^="/admin/supplier"] + [data-testid="new-feature-badge"]'
    expect(wrapper.findAll(selector)).toHaveLength(3)
    await wrapper.get(selector).trigger('click')
    expect(wrapper.findAll(selector)).toHaveLength(0)
    expect(useNewFeatureNoticeStore().isDismissed(41, NEW_FEATURE_NOTICES.paofuOps)).toBe(true)
    wrapper.unmount()
  })

  it('keeps lottery administration reachable and marks the selected pool management page', async () => {
    const wrapper = await mountAt('/admin/lottery')
    expect(hrefs(wrapper)).toContain('/admin/lottery')
    expect(wrapper.find('[aria-current="page"]').text()).toBe('lottery.adminTitle')
  })

  it('shows a pending badge only when the lightweight count is nonzero', async () => {
    adminSubsiteApi.get.mockResolvedValueOnce({ data: { count: 0 } })
    const empty = await mountAt('/admin/account-quality')
    await flushPromises()
    expect(empty.find('[data-testid="subsite-pending-badge"]').exists()).toBe(false)
    empty.unmount()

    adminSubsiteApi.get.mockResolvedValueOnce({ data: { count: 4 } })
    const pending = await mountAt('/admin/account-quality')
    await flushPromises()
    expect(pending.get('[data-testid="subsite-pending-badge"]').text()).toBe('4')
    expect(adminSubsiteApi.get).toHaveBeenLastCalledWith('/admin/collaboration/pending-count')
    pending.unmount()
  })

  it('keeps the current tab visible when the list changes on a narrow screen', async () => {
    const wrapper = await mountAt('/admin/oauth-apps/')
    const strip = wrapper.get('nav').element
    const tab = wrapper.get('a[aria-current="page"]').element
    expect(tab.getAttribute('href')).toBe('/admin/oauth-apps')
    Object.defineProperties(strip, { clientWidth: { value: 320 }, scrollWidth: { value: 1200 } })
    strip.getBoundingClientRect = () => new DOMRect(20, 0, 320, 44)
    tab.getBoundingClientRect = () => new DOMRect(720, 0, 100, 36)
    useAdminSettingsStore().setRequestCaptureEnabledLocal(true)
    await nextTick()
    expect(strip.scrollLeft).toBeGreaterThan(0)
    const left = strip.scrollLeft
    tab.getBoundingClientRect = () => new DOMRect(130, 0, 100, 36)
    useAdminSettingsStore().setRequestCaptureEnabledLocal(false)
    await nextTick()
    expect(strip.scrollLeft).toBe(left)
    wrapper.unmount()
  })

  it('keeps credential operations and hides request capture while the feature is off', async () => {
    const wrapper = await mountAt('/admin/token-guard-v2')
    expect(hrefs(wrapper)).toEqual([...smartOpsPaths, ...adminTabs])
    expect(wrapper.find('[aria-current="page"]').text()).toBe('tokenGuardV2.title')
  })

  it('lists request capture before the admin tabs when the feature is on', async () => {
    useAdminSettingsStore().setRequestCaptureEnabledLocal(true)
    const wrapper = await mountAt('/admin/request-captures')
    expect(hrefs(wrapper)).toEqual([...smartOpsPaths, '/admin/request-captures', ...adminTabs])
    expect(wrapper.find('[aria-current="page"]').text()).toBe('admin.requestCapture.title')
  })

  it('follows the feature switch without remounting', async () => {
    const wrapper = await mountAt('/admin/pelican-tests')
    expect(hrefs(wrapper)).not.toContain('/admin/request-captures')
    useAdminSettingsStore().setRequestCaptureEnabledLocal(true)
    await nextTick()
    expect(hrefs(wrapper)).toContain('/admin/request-captures')
  })

  it.each([
    ['/admin/load-balancer', 'loadBalancer.title'],
    ['/admin/collaboration', 'companySites.adminTitle'],
    ['/admin/usage-discount', 'usageDiscount.title'],
  ])('marks the current tab at %s', async (path, label) => {
    const wrapper = await mountAt(path)
    expect(wrapper.get('a[aria-current="page"]').attributes('href')).toBe(path)
    expect(wrapper.get('a[aria-current="page"]').text()).toBe(label)
  })

  it('hides administrator-only entries from observers', async () => {
    authFixture.store.user = { id: 42, role: 'observer' } as User
    authFixture.store.isAdmin = false
    const wrapper = await mountAt('/admin/pelican-tests')
    for (const path of adminTabs) expect(hrefs(wrapper)).not.toContain(path)
    expect(hrefs(wrapper)).not.toContain('/admin/qqbot/overview')
  })

  it('hides only the discount preview tab in simple mode', async () => {
    authFixture.store.isSimpleMode = true
    const wrapper = await mountAt('/admin/load-balancer')
    expect(hrefs(wrapper)).not.toContain('/admin/usage-discount')
    expect(hrefs(wrapper)).toContain('/admin/ai-ops')
    expect(hrefs(wrapper)).toContain('/admin/load-balancer')
    wrapper.unmount()
  })

  it('keeps the AI notice in the normal nav flow so dismissing it reserves no space', async () => {
    const wrapper = await mountAt('/admin/ai-ops')
    const entry = wrapper.get('a[href="/admin/ai-ops"]')
    const badge = wrapper.get('a[href="/admin/ai-ops"] + [data-testid="new-feature-badge"]')
    expect(entry.classes()).not.toContain('pr-16')
    expect(badge.classes()).not.toContain('absolute')
    await badge.trigger('click')
    await nextTick()
    expect(wrapper.find('a[href="/admin/ai-ops"] + [data-testid="new-feature-badge"]').exists()).toBe(false)
    expect(entry.classes()).not.toContain('pr-16')
  })

  it('keeps the discount preview announcement independent and persistent', async () => {
    const store = useNewFeatureNoticeStore()
    store.dismiss(41, NEW_FEATURE_NOTICES.aiOpsCodex)
    const first = await mountAt('/admin/usage-discount')
    const second = await mountAt('/admin/load-balancer')
    const selector = 'a[href="/admin/usage-discount"] + [data-testid="new-feature-badge"]'
    await first.get(selector).trigger('click')
    expect(second.find(selector).exists()).toBe(false)
    first.unmount(); second.unmount()
    setActivePinia(createPinia())
    authFixture.store.user = { id: 41, role: 'admin' } as User
    const reloaded = await mountAt('/admin/usage-discount')
    expect(reloaded.find(selector).exists()).toBe(false)
    expect(reloaded.find('a[href="/admin/load-balancer"] + [data-testid="new-feature-badge"]').exists()).toBe(true)
    reloaded.unmount()
  })

  it('shares the AI notice dismissal across entries and retains it after reloading preferences', async () => {
    useNewFeatureNoticeStore().dismiss(41, NEW_FEATURE_NOTICES.protocolFeatureSwitches)
    const first = await mountAt('/admin/ai-ops')
    const second = await mountAt('/admin/auto-config')
    expect(first.find('a[href="/admin/ai-ops"] + [data-testid="new-feature-badge"]').exists()).toBe(true)
    expect(second.find('a[href="/admin/ai-ops"] + [data-testid="new-feature-badge"]').exists()).toBe(true)
    await first.get('a[href="/admin/ai-ops"] + [data-testid="new-feature-badge"]').trigger('click')
    await nextTick()
    expect(second.find('a[href="/admin/ai-ops"] + [data-testid="new-feature-badge"]').exists()).toBe(false)
    first.unmount(); second.unmount()
    setActivePinia(createPinia())
    authFixture.store.user = { id: 41, role: 'admin' } as User
    const reloaded = await mountAt('/admin/ai-ops')
    expect(reloaded.find('a[href="/admin/ai-ops"] + [data-testid="new-feature-badge"]').exists()).toBe(false)
    expect(useNewFeatureNoticeStore().isDismissed(41, NEW_FEATURE_NOTICES.protocolFeatureSwitches)).toBe(true)
    reloaded.unmount()
  })

  it('uses the provider reconciliation notice on the existing profit entry', async () => {
    const wrapper = await mountAt('/admin/channel-config')
    await wrapper.get('a[href="/admin/channel-config"] + [data-testid="new-feature-badge"]').trigger('click')
    expect(useNewFeatureNoticeStore().isDismissed(41, NEW_FEATURE_NOTICES.channelConfig)).toBe(true)
    wrapper.unmount()
  })

  it('shares quality rest dismissal across navigation entries without dismissing other features', async () => {
    const first = await mountAt('/admin/account-quality')
    const second = await mountAt('/admin/auto-config')
    const selector = 'a[href="/admin/account-quality"] + [data-testid="new-feature-badge"]'
    expect(second.find(selector).exists()).toBe(true)
    await first.get(selector).trigger('click'); await nextTick()
    expect(second.find(selector).exists()).toBe(false)
    expect(useNewFeatureNoticeStore().isDismissed(41, NEW_FEATURE_NOTICES.qualityRetestRest)).toBe(true)
    expect(useNewFeatureNoticeStore().isDismissed(41, NEW_FEATURE_NOTICES.aiOpsCodex)).toBe(false)
    first.unmount(); second.unmount()
  })
})
