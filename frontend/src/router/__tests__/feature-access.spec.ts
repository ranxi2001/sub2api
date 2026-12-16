import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

type NavigationGuard = (
  to: Record<string, any>,
  from: Record<string, any>,
  next: ReturnType<typeof vi.fn>
) => Promise<void>

const routerHarness = vi.hoisted(() => ({
  guard: null as NavigationGuard | null,
}))

const authStore = vi.hoisted(() => ({
  checkAuth: vi.fn(),
  isAuthenticated: true,
  isAdmin: false,
  isObserver: false,
  canManageAccounts: false,
  isSimpleMode: false,
  hasPendingAuthSession: false,
}))

const appStore = vi.hoisted(() => ({
  siteName: 'Sub2API',
  backendModeEnabled: false,
  publicSettingsLoaded: false,
  cachedPublicSettings: null as null | {
    catfk_enabled?: boolean
    payment_enabled?: boolean
    risk_control_enabled?: boolean
    subscription_enabled?: boolean
    support_ticket_enabled?: boolean
    custom_menu_items?: []
  },
  fetchPublicSettings: vi.fn(),
}))

vi.mock('vue-router', () => ({
  createWebHistory: vi.fn(() => ({})),
  createRouter: vi.fn(() => ({
    beforeEach: vi.fn((guard: NavigationGuard) => {
      routerHarness.guard = guard
    }),
    afterEach: vi.fn(),
    onError: vi.fn(),
  })),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authStore,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))

vi.mock('@/stores/adminCompliance', () => ({
  useAdminComplianceStore: () => ({
    initialized: true,
    fetchStatus: vi.fn(),
    requireAcknowledgement: vi.fn(),
  }),
}))

vi.mock('@/composables/useNavigationLoading', () => ({
  useNavigationLoadingState: () => ({
    startNavigation: vi.fn(),
    endNavigation: vi.fn(),
    isLoading: { value: false },
  }),
}))

vi.mock('@/composables/useRoutePrefetch', () => ({
  useRoutePrefetch: () => ({
    triggerPrefetch: vi.fn(),
    cancelPendingPrefetch: vi.fn(),
    resetPrefetchState: vi.fn(),
  }),
}))

function createDeferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void
  const promise = new Promise<T>((resolvePromise) => {
    resolve = resolvePromise
  })
  return { promise, resolve }
}

function runGuard(meta: Record<string, unknown>, path: string, name = 'FeatureRoute') {
  if (!routerHarness.guard) {
    throw new Error('router guard was not registered')
  }

  const next = vi.fn()
  const navigation = routerHarness.guard(
    {
      path,
      fullPath: path,
      name,
      params: {},
      meta: { requiresAuth: true, ...meta },
    },
    {},
    next
  )
  return { navigation, next }
}

describe('feature route guard', () => {
  beforeAll(async () => {
    await import('@/router')
  })

  beforeEach(() => {
    authStore.isAuthenticated = true
    authStore.isAdmin = false
    authStore.isObserver = false
    authStore.canManageAccounts = false
    appStore.backendModeEnabled = false
    authStore.isSimpleMode = false
    appStore.publicSettingsLoaded = false
    appStore.cachedPublicSettings = null
    appStore.fetchPublicSettings.mockReset()
  })

  it('allows observers own usage in backend mode without opening other user or admin pages', async () => {
    appStore.backendModeEnabled = true
    authStore.isObserver = true
    for (const simple of [false, true]) {
      authStore.isSimpleMode = simple
      const own = runGuard({}, '/usage')
      await own.navigation
      expect(own.next).toHaveBeenCalledWith()
    }
    const admin = runGuard({ requiresAdmin: true }, '/admin/usage')
    await admin.navigation
    expect(admin.next).toHaveBeenCalledWith('/dashboard')
    const other = runGuard({}, '/keys')
    await other.navigation
    expect(other.next).toHaveBeenCalledWith('/login')
    authStore.isObserver = false
    const user = runGuard({}, '/usage')
    await user.navigation
    expect(user.next).toHaveBeenCalledWith('/login')
  })

  it.each([false, true])('allows observer personal pages and scoped account management in normal mode (simple=%s)', async simple => {
    Object.assign(authStore, { isObserver: true, canManageAccounts: true, isSimpleMode: simple })
    for (const path of ['/dashboard', '/keys', '/usage', '/profile']) {
      const own = runGuard({}, path)
      await own.navigation
      expect(own.next).toHaveBeenCalledWith()
    }
    const accounts = runGuard({ requiresAccountManagement: true }, '/admin/accounts')
    await accounts.navigation
    expect(accounts.next).toHaveBeenCalledWith()
    for (const path of ['/admin/users', '/admin/settings', '/admin/usage']) {
      const admin = runGuard({ requiresAdmin: true }, path)
      await admin.navigation
      expect(admin.next).toHaveBeenCalledWith('/dashboard')
    }
  })

  it.each([undefined, false, true])('requires explicit Catfk access (catfk_enabled=%s)', async enabled => {
    appStore.publicSettingsLoaded = true
    appStore.cachedPublicSettings = { catfk_enabled: enabled, payment_enabled: !enabled }
    const { navigation, next } = runGuard({}, '/catfk', 'CatfkRecharge')
    await navigation
    expect(next).toHaveBeenCalledOnce()
    if (enabled) expect(next).toHaveBeenCalledWith()
    else expect(next).toHaveBeenCalledWith('/dashboard')
  })

  it('waits for the first public-settings request before deciding payment access', async () => {
    const deferred = createDeferred<{ payment_enabled: boolean }>()
    appStore.fetchPublicSettings.mockImplementation(async () => {
      const settings = await deferred.promise
      appStore.cachedPublicSettings = settings
      appStore.publicSettingsLoaded = true
      return settings
    })

    const { navigation, next } = runGuard({ requiresPayment: true }, '/purchase')

    await vi.waitFor(() => expect(appStore.fetchPublicSettings).toHaveBeenCalledTimes(1))
    expect(next).not.toHaveBeenCalled()

    deferred.resolve({ payment_enabled: true })
    await navigation
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith()
  })

  it.each([
    ['payment', { requiresPayment: true }, '/purchase'],
    ['risk control', { requiresRiskControl: true }, '/admin/risk-control'],
    ['subscription', { requiresSubscription: true }, '/subscriptions'],
  ])('does not treat a failed %s settings load as explicitly disabled', async (_name, meta, path) => {
    authStore.isAdmin = meta.requiresRiskControl === true
    appStore.fetchPublicSettings.mockResolvedValue(null)

    const { navigation, next } = runGuard(meta, path)
    await navigation

    expect(appStore.publicSettingsLoaded).toBe(false)
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith()
  })

  it.each([
    ['payment', { requiresPayment: true }, { payment_enabled: false }, '/dashboard'],
    [
      'risk control',
      { requiresRiskControl: true },
      { risk_control_enabled: false },
      '/admin/settings',
    ],
    ['subscription', { requiresSubscription: true }, { subscription_enabled: false }, '/dashboard'],
  ])('redirects when loaded settings explicitly disable %s', async (_name, meta, settings, target) => {
    authStore.isAdmin = meta.requiresRiskControl === true
    appStore.cachedPublicSettings = settings
    appStore.publicSettingsLoaded = true

    const { navigation, next } = runGuard(meta, '/feature')
    await navigation

    expect(appStore.fetchPublicSettings).not.toHaveBeenCalled()
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith(target)
  })
})

describe('subscription route guard (opt-out flag)', () => {
  beforeEach(() => {
    authStore.isAdmin = false
    authStore.isSimpleMode = false
    appStore.publicSettingsLoaded = true
    appStore.fetchPublicSettings.mockReset()
  })

  it.each([
    ['missing key', {}],
    ['explicit true', { subscription_enabled: true }],
  ])('lets /subscriptions through when the flag is %s', async (_name, settings) => {
    appStore.cachedPublicSettings = settings

    const { navigation, next } = runGuard({ requiresSubscription: true }, '/subscriptions')
    await navigation

    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith()
  })

  it('sends admins to the admin dashboard when subscriptions are disabled', async () => {
    authStore.isAdmin = true
    appStore.cachedPublicSettings = { subscription_enabled: false }

    const { navigation, next } = runGuard({ requiresSubscription: true }, '/subscriptions')
    await navigation

    expect(next).toHaveBeenCalledWith('/admin/dashboard')
  })
})

describe('support ticket route guard (opt-in flag)', () => {
  beforeEach(() => {
    authStore.isAdmin = false
    authStore.isSimpleMode = false
    appStore.publicSettingsLoaded = true
    appStore.fetchPublicSettings.mockReset()
  })

  it.each([
    ['missing', {}, false, '/dashboard'],
    ['off', { support_ticket_enabled: false }, false, '/dashboard'],
    ['off for an admin', { support_ticket_enabled: false }, true, '/admin/settings'],
  ])('redirects when the switch is %s', async (_name, settings, admin, target) => {
    authStore.isAdmin = admin
    appStore.cachedPublicSettings = settings
    const { navigation, next } = runGuard({ requiresSupportTickets: true, requiresAdmin: admin }, '/support-tickets')
    await navigation
    expect(next).toHaveBeenCalledWith(target)
  })

  it('opens the pages when the switch is on', async () => {
    appStore.cachedPublicSettings = { support_ticket_enabled: true }
    const { navigation, next } = runGuard({ requiresSupportTickets: true }, '/support-tickets/7')
    await navigation
    expect(next).toHaveBeenCalledWith()
  })

  it('loads public settings before deciding', async () => {
    appStore.publicSettingsLoaded = false
    appStore.cachedPublicSettings = null
    appStore.fetchPublicSettings.mockImplementation(async () => {
      appStore.cachedPublicSettings = { support_ticket_enabled: true }
      appStore.publicSettingsLoaded = true
    })
    const { navigation, next } = runGuard({ requiresSupportTickets: true }, '/support-tickets')
    await navigation
    expect(appStore.fetchPublicSettings).toHaveBeenCalledTimes(1)
    expect(next).toHaveBeenCalledWith()
  })
})
