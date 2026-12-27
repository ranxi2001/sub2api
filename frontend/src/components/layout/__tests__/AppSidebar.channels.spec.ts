import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount, RouterLinkStub } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import { createPinia } from 'pinia'
import AppSidebar from '../AppSidebar.vue'
import FeatureSearch from '../FeatureSearch.vue'
import { buildFeatureSearchEntries } from '@/utils/featureSearch'

const auth = reactive({ isAdmin: true, isSimpleMode: true })
const adminSettings = reactive({ customMenuItems: [], smartOpsHiddenMenuItems: [], fetch: vi.fn(), paofuOpsEnabled: false })
const app = reactive({
  sidebarScrollTop: 0,
  publicSettingsLoaded: true,
  cachedPublicSettings: {
    available_channels_enabled: true,
    channel_monitor_enabled: true
  }
})

vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('@/stores', () => ({
  useAppStore: () => app,
  useAuthStore: () => auth,
  useSupportTicketStore: () => ({ unreadCount: 0 }),
  useOnboardingStore: () => ({}),
  useAdminSettingsStore: () => adminSettings
}))
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/admin/channels/monitor' }),
  useRouter: () => ({ getRoutes: () => [] })
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } })
}))
vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({ canUseBatchImage: { value: false }, refreshBatchImageAccess: vi.fn() })
}))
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

  it('keeps one copy of each link in the full admin sidebar', () => {
    auth.isSimpleMode = false
    const links = renderLinks()
    for (const path of ['/available-channels', '/monitor', '/admin/channels/monitor', '/admin/channels/pricing']) {
      expect(links().filter((link) => link === path)).toHaveLength(1)
    }
  })
})
