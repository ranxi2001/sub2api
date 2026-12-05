import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'

const state = vi.hoisted(() => ({
  auth: { checkAuth: vi.fn(), isAuthenticated: false, isAdmin: false, isObserver: false, canManageAccounts: false, isSimpleMode: false, hasPendingAuthSession: false },
  app: { siteName: 'Isolated fixture', publicSettingsLoaded: true, cachedPublicSettings: {}, backendModeEnabled: false },
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => state.auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => state.app }))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => ({ customMenuItems: [] }) }))
vi.mock('@/stores/adminCompliance', () => ({ useAdminComplianceStore: () => ({ initialized: true }) }))
vi.mock('@/composables/useNavigationLoading', () => ({ useNavigationLoadingState: () => ({ startNavigation: vi.fn(), endNavigation: vi.fn() }) }))
vi.mock('@/composables/useRoutePrefetch', () => ({ useRoutePrefetch: () => ({ triggerPrefetch: vi.fn() }) }))
vi.mock('@/views/admin/UsageView.vue', () => ({ default: defineComponent({ template: '<div>Admin errors</div>' }) }))
vi.mock('@/views/auth/LoginView.vue', () => ({ default: defineComponent({ template: '<div>Login</div>' }) }))
vi.mock('@/views/user/DashboardView.vue', () => ({ default: defineComponent({ template: '<div>User</div>' }) }))
import router from '@/router'

describe('real router authorization for error-report links', () => {
  const target = '/admin/usage?' + new URLSearchParams({
    tab: 'errors', start_date: '2026-12-04T09:32:00.123Z', end_date: '2026-12-04T09:37:00.123Z',
    account_id: '42', model: 'model/a + 漢', error_code: 'rate_limit_exceeded',
    report_key: 'a'.repeat(32), reason_key: 'b'.repeat(32), report_balance_mode: 'collapse',
  }).toString()
  beforeEach(async () => {
    vi.stubGlobal('scrollTo', vi.fn())
    Object.assign(state.auth, { isAuthenticated: true, isAdmin: false, isObserver: false })
    await router.push('/dashboard')
    state.auth.isAuthenticated = false
  })
  afterEach(() => vi.unstubAllGlobals())
  it('retains the exact full URL through anonymous login and administrator return', async () => {
    await router.push(target)
    expect(router.currentRoute.value.path).toBe('/login')
    expect(router.currentRoute.value.query.redirect).toBe(target)
    const saved = router.currentRoute.value.query.redirect as string
    Object.assign(state.auth, { isAuthenticated: true, isAdmin: true })
    await router.push(saved)
    expect(router.currentRoute.value.fullPath).toBe(target)
    expect(router.currentRoute.value.query.model).toBe('model/a + 漢')
    expect(router.currentRoute.value.meta.requiresAdmin).toBe(true)
  })
  it.each([false, true])('rejects a logged-in non-admin (observer=%s)', async observer => {
    Object.assign(state.auth, { isAuthenticated: true, isObserver: observer })
    await router.push(target)
    expect(router.currentRoute.value.path).toBe('/dashboard')
  })
})
