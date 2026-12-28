import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import { createPinia } from 'pinia'
import AppSidebar from '../AppSidebar.vue'
import FeatureSearch from '../FeatureSearch.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import CustomUpstreamView from '@/views/admin/CustomUpstreamView.vue'
import ChannelConfigView from '@/views/admin/ChannelConfigView.vue'
import zhChannelConfig from '@/i18n/locales/zh/channelConfig'
import zhCommon from '@/i18n/locales/zh/common'
import { buildFeatureSearchEntries, searchFeatures } from '@/utils/featureSearch'

const auth = reactive({ isAdmin: true, isSimpleMode: true, user: undefined as { id: number } | undefined })
const adminSettings = reactive({ customMenuItems: [], smartOpsHiddenMenuItems: [], fetch: vi.fn(), paofuOpsEnabled: false })
const app = reactive({
  sidebarScrollTop: 0,
  publicSettingsLoaded: true,
  cachedPublicSettings: {
    available_channels_enabled: true,
    channel_monitor_enabled: true
  }
})

const pending = vi.hoisted(() => vi.fn().mockResolvedValue({ data: { count: 0 } }))
vi.mock('@/api/client', async importOriginal => ({
  ...await importOriginal<typeof import('@/api/client')>(), apiClient: { get: pending }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores', () => ({
  useAppStore: () => app,
  useAuthStore: () => auth,
  useSupportTicketStore: () => ({ unreadCount: 0 }),
  useOnboardingStore: () => ({}),
  useAdminSettingsStore: () => adminSettings
}))
vi.mock('vue-router', async importOriginal => ({
  ...await importOriginal<typeof import('vue-router')>(),
  useRoute: () => ({ path: '/admin/channels/monitor', query: {} }),
  useRouter: () => ({ getRoutes: () => [] }),
  onBeforeRouteLeave: () => undefined
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } })
}))
vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({ canUseBatchImage: { value: false }, refreshBatchImageAccess: vi.fn() })
}))
vi.mock('@/components/admin/operations/MatureProvidersPanel.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/common/VersionBadge.vue', () => ({ default: { template: '<span />' } }))

enableAutoUnmount(afterEach)

function renderLinks() {
  const wrapper = mount(AppSidebar, { global: { plugins: [createPinia()], stubs: { AnnouncementBell: true, RouterLink: RouterLinkStub, FeatureSearch: true } } })
  return () => wrapper.findAllComponents(RouterLinkStub).map((link) => link.props('to'))
}

describe('channel navigation', () => {
  beforeEach(() => {
    auth.isAdmin = true
    auth.isSimpleMode = true
    adminSettings.paofuOpsEnabled = false
    app.cachedPublicSettings = { available_channels_enabled: true, channel_monitor_enabled: true }
    vi.stubGlobal('matchMedia', () => ({ matches: false }))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('shows the pending review count on the collaboration link', async () => {
    auth.isSimpleMode = false
    pending.mockResolvedValueOnce({ data: { count: 3 } })
    const wrapper = mount(AppSidebar, { global: { plugins: [createPinia()], stubs: { AnnouncementBell: true, RouterLink: RouterLinkStub, FeatureSearch: true } } })
    await flushPromises()
    await wrapper.findAll("button").find(button => button.text().includes("accountOps.smartTitle"))!.trigger("click")
    const link = wrapper.findAllComponents(RouterLinkStub).find(item => item.props('to') === '/admin/collaboration')
    expect(link?.get('[data-testid="sidebar-nav-badge"]').text()).toBe('3')
  })

  it.each([true, false])('honors both public switches independently in simple mode (admin=%s)', async (isAdmin) => {
    auth.isAdmin = isAdmin
    const links = renderLinks()
    expect(links()).toContain('/available-channels')
    expect(links()).toContain('/monitor')
    expect(links().includes('/admin/channels/monitor')).toBe(isAdmin)
    expect(links()).not.toContain('/admin/channels/pricing')
    expect(links()).not.toContain('/subscriptions')

    app.cachedPublicSettings.channel_monitor_enabled = false
    await nextTick()
    expect(links()).toContain('/available-channels')
    expect(links()).not.toContain('/monitor')
    expect(links()).not.toContain('/admin/channels/monitor')

    app.cachedPublicSettings = { available_channels_enabled: false, channel_monitor_enabled: true }
    await nextTick()
    expect(links()).not.toContain('/available-channels')
    expect(links()).toContain('/monitor')
    expect(links().includes('/admin/channels/monitor')).toBe(isAdmin)
  })

  it('names the upstream page apart from channel pricing and still finds it by its former name', () => {
    expect(zhChannelConfig.title).not.toBe(zhCommon.nav.channelManagement)
    auth.isSimpleMode = false
    const wrapper = mount(AppSidebar, { global: { plugins: [createPinia()], stubs: { AnnouncementBell: true, RouterLink: RouterLinkStub, FeatureSearch: true } } })
    const entries = buildFeatureSearchEntries(wrapper.getComponent(FeatureSearch).props('items'))
    expect(searchFeatures(entries, 'channelConfig.formerTitle').map(entry => entry.label)).toEqual(['channelConfig.title'])
  })

  it('gates the supplier section and its search entries together', async () => {
    auth.isSimpleMode = false
    const wrapper = mount(AppSidebar, { global: { plugins: [createPinia()], stubs: { AnnouncementBell: true, RouterLink: RouterLinkStub, FeatureSearch: true } } })
    const searchPaths = () => buildFeatureSearchEntries(wrapper.getComponent(FeatureSearch).props('items'))
      .map(entry => entry.path).filter(path => path.startsWith('/admin/supplier'))
    await wrapper.findAll('button').find(button => button.text().includes('accountOps.smartTitle'))!.trigger('click')
    expect(wrapper.text()).not.toContain('supplierPortal.ops')
    expect(searchPaths()).toEqual([])
    adminSettings.paofuOpsEnabled = true
    await nextTick()
    expect(wrapper.text()).toContain('supplierPortal.ops')
    expect(searchPaths()).toEqual(['/admin/suppliers', '/admin/supplier-board', '/admin/supplier-settings'])
    expect(wrapper.findAllComponents(RouterLinkStub).filter(link => link.props('to') === '/admin/suppliers')).toHaveLength(1)
    adminSettings.paofuOpsEnabled = false
    await nextTick()
    expect(searchPaths()).toEqual([])
    expect(wrapper.text()).not.toContain('supplierPortal.adminTitle')
  })

  it('announces custom interfaces in the sidebar and on the page until one of them is dismissed', async () => {
    auth.isSimpleMode = false
    auth.user = { id: 1 }
    const { priceRules, customUpstream } = NEW_FEATURE_NOTICES
    const show = () => {
      const pinia = createPinia()
      const sidebar = mount(AppSidebar, { global: { plugins: [pinia], stubs: { AnnouncementBell: true, RouterLink: RouterLinkStub, FeatureSearch: true } } })
      const page = mount(CustomUpstreamView, { global: { plugins: [pinia], stubs: { AppLayout: { template: '<div><slot /></div>' }, CustomApiList: true, RewriteRules: true } } })
      const badge = (wrapper: VueWrapper, id: string) => wrapper.findAllComponents(NewFeatureBadge).filter(item => item.props('noticeId') === id).flatMap(item => item.findAll('button'))
      return { entries: (id = customUpstream as string) => [...badge(sidebar as VueWrapper, id), ...badge(page as VueWrapper, id)], close: () => { sidebar.unmount(); page.unmount() } }
    }
    for (const entry of [0, 1]) {
      localStorage.setItem('sub2api:new-feature-notices:v1:1', JSON.stringify([priceRules]))
      const first = show()
      expect(first.entries(priceRules)).toHaveLength(0)
      expect(first.entries()).toHaveLength(2)
      await first.entries()[entry].trigger('click')
      expect(first.entries()).toHaveLength(0)
      first.close()
      const later = show()
      expect(later.entries()).toHaveLength(0)
      expect(later.entries(priceRules)).toHaveLength(0)
      later.close()
    }
    localStorage.clear()
    auth.user = undefined
  })

  it('keeps the menu and upstream page badge in sync across notices and reloads', async () => {
    auth.isSimpleMode = false
    auth.user = { id: 1 }
    const { channelConfig, upstreamConnect, priceRules } = NEW_FEATURE_NOTICES
    localStorage.setItem('sub2api:new-feature-notices:v1:1', JSON.stringify([channelConfig]))
    const open = async () => {
      const pinia = createPinia()
      const sidebar = mount(AppSidebar, { global: { plugins: [pinia], stubs: { AnnouncementBell: true, RouterLink: RouterLinkStub, FeatureSearch: true } } })
      if (!sidebar.findAllComponents(RouterLinkStub).some(link => link.props('to') === '/admin/channel-config')) {
        await sidebar.findAll('button').find(button => button.text().includes('accountOps.smartTitle'))!.trigger('click')
      }
      const page = mount(ChannelConfigView, { global: { plugins: [pinia], stubs: { AppLayout: { template: '<div><slot /></div>' }, RouterLink: RouterLinkStub, SmartOpsNav: true } } })
      const badges = (id: string) => [sidebar, page].flatMap(wrapper => wrapper.findAllComponents(NewFeatureBadge))
        .filter(item => item.props('noticeId') === id).flatMap(item => item.findAll('button'))
      return { badges, close: () => { sidebar.unmount(); page.unmount() } }
    }
    const first = await open()
    expect(first.badges(channelConfig)).toHaveLength(0)
    expect(first.badges(upstreamConnect)).toHaveLength(2)
    await first.badges(upstreamConnect)[1].trigger('click')
    expect(first.badges(upstreamConnect)).toHaveLength(0)
    first.close()
    const later = await open()
    const future = mount(NewFeatureBadge, { props: { noticeId: priceRules, userId: 1 }, global: { plugins: [createPinia()] } })
    expect(future.find('button').exists()).toBe(true)
    expect(later.badges(channelConfig)).toHaveLength(0)
    expect(later.badges(upstreamConnect)).toHaveLength(0)
    later.close()
    future.unmount()
    localStorage.clear()
    auth.user = undefined
  })

  it('keeps one copy of each link in the full admin sidebar', () => {
    auth.isSimpleMode = false
    const links = renderLinks()
    for (const path of ['/available-channels', '/monitor', '/admin/channels/monitor', '/admin/channels/pricing']) {
      expect(links().filter((link) => link === path)).toHaveLength(1)
    }
  })
})
