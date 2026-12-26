import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createPinia } from 'pinia'
import { reactive } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AppSidebar from '../AppSidebar.vue'
import zh from '@/i18n/locales/zh'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

const fixture = vi.hoisted(() => ({ auth: {} as any, app: {} as any, admin: {} as any }))
vi.mock('@/stores', () => ({
  useAuthStore: () => fixture.auth, useAppStore: () => fixture.app,
  useAdminSettingsStore: () => fixture.admin,
  useOnboardingStore: () => ({ isCurrentStep: () => false }),
  useSupportTicketStore: () => ({ userUnread: 123, adminPending: 2 })
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => fixture.app }))
vi.mock('@/composables/useBatchImageAccess', () => ({ useBatchImageAccess: () => ({ canUseBatchImage: { value: false }, refreshBatchImageAccess: vi.fn() }) }))
let wrapper: ReturnType<typeof mount> | undefined
beforeEach(() => {
  localStorage.clear()
  fixture.auth = reactive({ isAdmin: false, isObserver: false, isSimpleMode: false, user: { id: 1177 } })
  fixture.app = reactive({ sidebarCollapsed: false, mobileOpen: false, sidebarScrollTop: 0, siteName: 'Preview', docUrl: 'https://example.com/docs', publicSettingsLoaded: true,
    cachedPublicSettings: { payment_enabled: true, subscription_enabled: true, support_ticket_enabled: true, channel_monitor_enabled: true },
    backendModeEnabled: false, setMobileOpen(value: boolean) { fixture.app.mobileOpen = value }, toggleSidebar() { fixture.app.sidebarCollapsed = !fixture.app.sidebarCollapsed } })
  fixture.admin = reactive({ customMenuItems: [], smartOpsHiddenMenuItems: [], fetch: vi.fn() })
})
afterEach(() => { wrapper?.unmount(); document.body.innerHTML = ''; vi.restoreAllMocks() })
async function setup(hubs = false, video = false, appGrants = false) {
  const paths = ['/dashboard', '/keys', '/usage', '/purchase', '/orders', '/redeem', '/subscriptions', '/profile', '/monitor', '/support-tickets', '/support-tickets/:id', '/security-records', ...(hubs ? ['/connect', '/billing'] : [])]
  if (video) paths.push('/video-tasks')
  if (appGrants) paths.push('/settings/app-grants')
  const router = createRouter({ history: createMemoryHistory(), routes: [...paths.map(path => ({ path, component: { template: '<div />' } })), { path: '/:pathMatch(.*)*', component: { template: '<div />' } }] })
  await router.push('/dashboard')
  await router.isReady()
  wrapper = mount(AppSidebar, { attachTo: document.body, global: { plugins: [createPinia(), router, createI18n({ legacy: false, locale: 'zh', messages: { zh } })], stubs: { CustomerSidebarSummary: true, VersionBadge: true, AnnouncementBell: { template: '<button>公告</button>' } } } })
  await flushPromises()
  return router
}
const paths = () => wrapper!.findAll('nav a').map(link => link.attributes('href'))

describe('customer navigation rendered behavior', () => {
  it('keeps custom pages configured when their sidebar links are hidden', async () => {
    fixture.auth.isAdmin = true
    fixture.app.cachedPublicSettings.custom_menu_items = [{ id: 'docs', label: 'Docs', visibility: 'user' }]
    fixture.admin.customMenuItems = [{ id: 'tools', label: 'Tools', visibility: 'admin' }]
    await setup()
    expect(paths()).toEqual(expect.arrayContaining(['/custom/docs', '/custom/tools']))
    fixture.app.cachedPublicSettings.custom_menu_items[0].hide_in_sidebar = true
    fixture.admin.customMenuItems[0].hide_in_sidebar = true
    await flushPromises()
    expect(paths().filter(path => path?.startsWith('/custom/'))).toEqual([])
  })
  it('filters optional tools from the menu and search while keeping direct access', async () => {
    const hidden = ['/connect', '/video-tasks', '/settings/app-grants', '/billing', '/security-records']
    fixture.app.cachedPublicSettings.sidebar_hidden_menu_items = hidden
    const router = await setup(true, true, true)
    for (const path of hidden) expect(paths()).not.toContain(path)
    expect(wrapper!.find('[data-customer-section="connect"]').exists()).toBe(false)
    await wrapper!.get('[aria-haspopup="dialog"]').trigger('click')
    await flushPromises()
    expect(document.querySelector('[role=listbox]')!.textContent).not.toMatch(/接入中心|已授权应用|视频任务|账单与兑换|安全记录/)
    await router.push('/connect')
    expect(router.currentRoute.value.path).toBe('/connect')
    fixture.app.cachedPublicSettings.sidebar_hidden_menu_items = []
    await flushPromises()
    expect(paths()).toEqual(expect.arrayContaining(hidden))
  })
  it.each([false, true])('applies admin and personal preferences in simple mode=%s', async simple => {
    Object.assign(fixture.auth, { isAdmin: true, isSimpleMode: simple })
    fixture.app.cachedPublicSettings.risk_control_enabled = false
    fixture.admin.sidebarHiddenMenuItems = ['/connect', '/settings/app-grants', '/admin/media-generation',
      '/admin/proxies', '/admin/ip-audit', '/admin/redeem', '/admin/promo-codes']
    await setup(true, true, true)
    for (const path of fixture.admin.sidebarHiddenMenuItems) expect(paths()).not.toContain(path)
    expect(wrapper!.text()).not.toContain('安全审计')
    expect(paths()).toContain('/admin/settings')
  })
  it('keeps billing, purchase and usage in navigation without a duplicate account card', async () => {
    fixture.app.cachedPublicSettings.teams_enabled = true
    const router = await setup(true)
    for (const route of ['/dashboard', '/teams/7']) {
      await router.push(route)
      await flushPromises()
      expect(wrapper!.find('[data-testid="customer-sidebar-summary"]').exists()).toBe(false)
      expect(wrapper!.text()).not.toContain('今日已用')
      for (const path of ['/usage', '/billing', '/purchase', '/teams']) {
        const links = wrapper!.findAll(`a[href="${path}"]`)
        expect(links).toHaveLength(1)
        expect(links[0].element.closest('nav')).not.toBeNull()
      }
    }
  })
  it('exposes video history in the user tools section and mobile search only', async () => {
    await setup(false, true)
    expect(paths()).toContain('/video-tasks')
    expect(wrapper!.get('a[href="/video-tasks"]').text()).toContain('视频任务')
    fixture.auth.isAdmin = true
    await flushPromises()
    expect(paths()).not.toContain('/video-tasks')
  })
  it('uses the configured documentation URL and rejects unsafe schemes', async () => {
    await setup()
    expect(wrapper!.get('a[href="https://example.com/docs"]').attributes('rel')).toBe('noopener noreferrer')
    fixture.app.docUrl = 'javascript:alert(1)'
    await flushPromises()
    expect(wrapper!.find('nav a[target="_blank"]').exists()).toBe(false)
  })
  it('groups visible routes and does not mistake catch-all routes for optional hubs', async () => {
    await setup()
    expect(wrapper!.findAll('[data-customer-section]').map(section => section.attributes('data-customer-section'))).toEqual(['workspace', 'account', 'support'])
    expect(paths()).toContain('/keys')
    expect(paths()).not.toContain('/connect')
    expect(paths()).not.toContain('/settings/app-grants')
    expect(paths()).not.toContain('/billing')
    expect(wrapper!.get('[data-customer-section="support"]').text()).toContain('99+')
  })
  it('shows authorized apps in tools when its route exists without the connect hub', async () => {
    await setup(false, false, true)
    expect(wrapper!.get('[data-customer-section="connect"] a[href="/settings/app-grants"]').text()).toContain('已授权应用')
    expect(paths()).not.toContain('/connect')
    Object.assign(fixture.auth, { isAdmin: true, isSimpleMode: true })
    await flushPromises()
    expect(paths().filter(path => path === '/settings/app-grants')).toHaveLength(1)
  })
  it('uses one billing entry for balance, orders and redemption', async () => {
    await setup(true)
    expect(paths()).toContain('/billing')
    expect(paths()).not.toContain('/redeem')
    expect(wrapper!.get('a[href="/billing"]').text()).toContain('账单与兑换')
  })
  it('filters payment, subscription, tickets and batch images before grouping and searching', async () => {
    Object.assign(fixture.app.cachedPublicSettings, { payment_enabled: false, subscription_enabled: false, support_ticket_enabled: false })
    await setup(true)
    for (const path of ['/purchase', '/orders', '/subscriptions', '/support-tickets', '/batch-image']) expect(paths()).not.toContain(path)
    await wrapper!.get('[aria-haspopup="dialog"]').trigger('click')
    await flushPromises()
    const options = document.querySelector('[role=listbox]')!.textContent!
    expect(options).toContain('接入中心')
    expect(options).not.toContain('我的订单')
    expect(options).not.toContain('系统设置')
  })
  it('reveals the active nested route after search/deep navigation and supports icon mode', async () => {
    const router = await setup(true)
    const toggle = wrapper!.get('[data-customer-section="support"] button')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await router.push('/support-tickets/42')
    await flushPromises()
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(wrapper!.get('a[href="/support-tickets"]').attributes('aria-current')).toBe('page')
    await toggle.trigger('click')
    fixture.app.sidebarCollapsed = true
    await flushPromises()
    expect(wrapper!.get('a[href="/support-tickets"]').isVisible()).toBe(true)
    expect(wrapper!.get('a[href="/keys"]').attributes('aria-label')).toBe('API 密钥')
  })
  it('reopens the current section when search selects the same route', async () => {
    await setup()
    const toggle = wrapper!.get('[data-customer-section="workspace"] button')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await wrapper!.get('[aria-haspopup="dialog"]').trigger('click')
    await flushPromises()
    const input = document.querySelector<HTMLInputElement>('[role="combobox"]')!
    input.value = '/dashboard'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await flushPromises()
    expect(toggle.attributes('aria-expanded')).toBe('true')
  })
  it('preserves simple mode and excludes backend-only customers from search', async () => {
    fixture.auth.isSimpleMode = true
    await setup(true)
    expect(paths()).toContain('/connect')
    for (const path of ['/usage', '/purchase', '/billing', '/redeem']) expect(paths()).not.toContain(path)
    fixture.app.backendModeEnabled = true
    await flushPromises()
    expect(wrapper!.find('[aria-haspopup="dialog"]').exists()).toBe(false)
  })
  it('keeps the QQ sidebar entry active on direct subpage visits and clears it when leaving', async () => {
    fixture.auth.isAdmin = true
    const router = await setup()
    await router.push('/admin/qqbot/records')
    await flushPromises()
    expect(wrapper!.get('nav a.sidebar-link-active[aria-current="page"]').attributes('href')).toBe('/admin/qqbot/overview')
    await router.push('/admin/lottery')
    await flushPromises()
    expect(wrapper!.get('nav a.sidebar-link-active').attributes('href')).toBe('/admin/lottery')
  })
  it('groups load balancing and collaboration under smart ops and preserves simple mode', async () => {
    fixture.auth.isAdmin = true
    const router = await setup()
    expect(paths()).not.toContain('/admin/load-balancer')
    expect(paths()).not.toContain('/admin/collaboration')

    await router.push('/admin/load-balancer')
    await flushPromises()
    expect(wrapper!.get('nav a.sidebar-link-active').text()).toBe('负载均衡')
    expect(wrapper!.get('nav a[href="/admin/collaboration"]').text()).toBe('团队分站')
    fixture.auth.isSimpleMode = true
    await flushPromises()
    expect(paths()).toContain('/admin/load-balancer')
    expect(paths()).not.toContain('/admin/collaboration')
  })
  it('hides the usage discount entry in the admin sidebar in simple mode', async () => {
    Object.assign(fixture.auth, { isAdmin: true, isSimpleMode: true })
    await setup()
    const smartOps = wrapper!.findAll('button.sidebar-link').find(button => button.text().includes('智能运维'))
    expect(smartOps).toBeDefined()
    await smartOps!.trigger('click')
    await flushPromises()
    expect(paths()).not.toContain('/admin/usage-discount')
    expect(paths()).toContain('/admin/ai-ops')
  })
  it.each(['admin', 'user', 'observer'].flatMap(role => [false, true].flatMap(backend =>
    [false, true].map(simple => ({ role, backend, simple }))
  )))('keeps permitted personal links for $role (backend=$backend, simple=$simple)', async ({ role, backend, simple }) => {
    Object.assign(fixture.auth, { isAdmin: role === 'admin', isObserver: role === 'observer', isSimpleMode: simple })
    fixture.app.backendModeEnabled = backend
    await setup(true)
    const visible = paths()
    const personal = role === 'admin' ? !simple : !backend
    expect(visible.filter(value => value === '/keys')).toHaveLength(role === 'admin' || personal ? 1 : 0)
    expect(visible.filter(value => value === '/profile')).toHaveLength(personal ? 1 : 0)
    const usage = role === 'observer' || (role === 'admin' ? !simple : !backend && !simple)
    expect(visible.filter(value => value === '/usage')).toHaveLength(usage ? 1 : 0)
    expect(visible.includes('/admin/accounts')).toBe(role !== 'user')
    expect(visible.includes('/admin/users')).toBe(role === 'admin' && !simple)
    expect(wrapper!.find('[data-customer-section]').exists()).toBe(role !== 'admin' && !backend)
    expect(wrapper!.find('[aria-haspopup="dialog"]').exists()).toBe(role === 'admin' || !backend)
    if (role === 'observer') {
      expect(visible.filter(path => path?.startsWith('/admin/'))).toEqual(['/admin/accounts'])
      expect(visible.includes('/dashboard')).toBe(!backend)
      if (backend) expect(visible).toEqual(['/admin/accounts', '/usage'])
    }
  })
  it('keeps observer search aligned with permitted navigation and feature switches', async () => {
    fixture.auth.isObserver = true
    Object.assign(fixture.app.cachedPublicSettings, { payment_enabled: false, subscription_enabled: false, support_ticket_enabled: false })
    await setup(true)
    for (const path of ['/keys', '/usage', '/profile', '/admin/accounts']) expect(paths()).toContain(path)
    for (const path of ['/purchase', '/orders', '/subscriptions', '/support-tickets']) expect(paths()).not.toContain(path)
    await wrapper!.get('[aria-haspopup="dialog"]').trigger('click')
    await flushPromises()
    const options = document.querySelector('[role=listbox]')!.textContent!
    for (const label of ['账号管理', 'API 密钥', '使用记录', '个人资料']) expect(options).toContain(label)
    for (const label of ['我的订单', '我的订阅', '工单', '系统设置', '用户管理']) expect(options).not.toContain(label)
  })
  it('keeps observer usage reachable in simple icon mode and closes mobile navigation on selection', async () => {
    Object.assign(fixture.auth, { isObserver: true, isSimpleMode: true })
    const router = await setup(true)
    Object.assign(fixture.app, { sidebarCollapsed: true, mobileOpen: true })
    await flushPromises()
    for (const path of ['/keys', '/usage', '/profile']) expect(wrapper!.get(`nav a[href="${path}"]`).isVisible()).toBe(true)
    expect(wrapper!.get('nav a[href="/usage"]').attributes('aria-label')).toBe('使用记录')
    await wrapper!.get('nav a[href="/usage"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/usage')
    await vi.waitFor(() => expect(fixture.app.mobileOpen).toBe(false))
    fixture.app.backendModeEnabled = true
    await flushPromises()
    expect(paths()).toEqual(['/admin/accounts', '/usage'])
    expect(wrapper!.find('[aria-haspopup="dialog"]').exists()).toBe(false)
  })
  it.each([false, true])('keeps the owner notice independent of collaboration (admin: %s)', async (admin) => {
    fixture.auth.isAdmin = admin
    fixture.app.cachedPublicSettings.subsites_enabled = true
    const key = 'sub2api:new-feature-notices:v1:1177'
    localStorage.setItem(key, JSON.stringify([NEW_FEATURE_NOTICES.companyCollaboration]))
    await setup(true)
    const badge = 'a[href="/my-sites"] [data-testid="new-feature-badge"]'
    await wrapper!.get(badge).trigger('click')
    expect(wrapper!.find(badge).exists()).toBe(false)
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual(expect.arrayContaining([
      NEW_FEATURE_NOTICES.companyCollaboration, NEW_FEATURE_NOTICES.subsiteConsole
    ]))
    wrapper!.unmount()
    await setup(true)
    expect(wrapper!.find(badge).exists()).toBe(false)
  })
  it('shows and persists independent admin notices without reviving older dismissed features', async () => {
    fixture.auth.isAdmin = true
    fixture.app.cachedPublicSettings.teams_enabled = true
    const key = 'sub2api:new-feature-notices:v1:1177'
    localStorage.setItem(key, JSON.stringify([NEW_FEATURE_NOTICES.protocolFeatureSwitches, NEW_FEATURE_NOTICES.companyCollaboration]))
    await setup(true)
    const teamNotice = 'a[href="/teams"] [data-testid="new-feature-badge"]'
    await wrapper!.get(teamNotice).trigger('click')
    expect(wrapper!.find(teamNotice).exists()).toBe(false)
    expect(JSON.parse(localStorage.getItem(key)!)).toContain(NEW_FEATURE_NOTICES.teamWorkspace)
    const connect = wrapper!.get('a[href="/connect"]')
    await connect.get('[data-testid="new-feature-badge"]').trigger('click')
    expect(wrapper!.get('a[href="/billing"]').find('[data-testid="new-feature-badge"]').exists()).toBe(true)
    expect(JSON.parse(localStorage.getItem(key)!)).toContain(NEW_FEATURE_NOTICES.protocolFeatureSwitches)
    wrapper!.unmount()
    await setup(true)
    expect(wrapper!.find(teamNotice).exists()).toBe(false)
    expect(wrapper!.get('a[href="/connect"]').find('[data-testid="new-feature-badge"]').exists()).toBe(false)
  })
})
