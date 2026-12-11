// Adapted from kiss-kedaya/sub2api 7c17e8a01 BillingView.spec.ts:
// reactive account/settings fixtures and feature-gated billing assertions.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { reactive } from 'vue'
import BillingView from '../BillingView.vue'

const state = vi.hoisted(() => ({
  user: { id: 7, balance: 25.5, frozen_balance: 4 }, isAuthenticated: true, $onAction: () => () => {}, isAdmin: false, isSimpleMode: false, refreshUser: vi.fn(),
}))
const settings = vi.hoisted(() => ({ payment_enabled: true, subscription_enabled: true, payment_balance_disabled: false }))
const summaryAPI = vi.hoisted(() => ({ getDashboardStats: vi.fn() }))
vi.mock('@/api/usage', () => ({ usageAPI: summaryAPI }))
let auth: typeof state
let app: { cachedPublicSettings: typeof settings }
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('vue-i18n', async original => ({ ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('../UserOrdersView.vue', () => ({ __esModule: true, default: { template: '<div data-testid="orders">Existing orders</div>' } }))
vi.mock('../RedeemView.vue', () => ({ __esModule: true, default: { template: '<div data-testid="redeem">Existing redemption form and history</div>' } }))
enableAutoUnmount(afterEach)
beforeEach(() => {
  localStorage.clear()
  vi.clearAllMocks()
  auth = reactive({ ...state, user: { id: 7, balance: 25.5, frozen_balance: 4 } })
  app = reactive({ cachedPublicSettings: { ...settings } })
  state.refreshUser.mockResolvedValue(undefined)
  summaryAPI.getDashboardStats.mockResolvedValue({ today_actual_cost: 1.25 })
})
async function open(path = '/billing') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: BillingView }] })
  await router.push(path)
  const wrapper = mount(BillingView, { global: { plugins: [router, createPinia()], stubs: { AppLayout: { template: '<main><slot /></main>' } } } })
  await flushPromises()
  return { wrapper, router }
}
describe('billing hub', () => {
  it('shares live account balance and mounts the existing orders or redemption page', async () => {
    const { wrapper, router } = await open()
    expect(wrapper.get('[data-testid="billing-balance"]').text()).toBe('$25.50')
    expect(wrapper.get('[data-testid="billing-frozen"]').text()).toBe('$4.00')
    expect(wrapper.get('[data-testid="billing-total"]').text()).toBe('$29.50')
    expect(wrapper.get('[data-testid="billing-today"]').text()).toBe('$1.2500')
    expect(summaryAPI.getDashboardStats).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="orders"]').exists()).toBe(true)
    await wrapper.get('[data-testid="billing-tab-redeem"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.tab).toBe('redeem')
    expect(wrapper.find('[data-testid="redeem"]').exists()).toBe(true)
    auth.user.balance = 42
    await flushPromises()
    expect(wrapper.get('[data-testid="billing-balance"]').text()).toBe('$42.00')
  })
  it('opens the redemption form from the billing redemption tab URL', async () => {
    const { wrapper } = await open('/billing?tab=redeem')
    expect(wrapper.get('[data-testid="billing-tab-redeem"]').attributes('aria-current')).toBe('page')
    expect(wrapper.find('[data-testid="redeem"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="orders"]').exists()).toBe(false)
  })
  it('hides unavailable checkout and order surfaces and honors direct redemption URLs', async () => {
    app.cachedPublicSettings.payment_enabled = false
    app.cachedPublicSettings.subscription_enabled = false
    const { wrapper } = await open('/billing?tab=orders')
    expect(wrapper.find('[data-testid="orders"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="redeem"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="billing-recharge"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="billing-subscriptions"]').exists()).toBe(false)
  })
  it('keeps subscriptions available when balance top-up is closed', async () => {
    app.cachedPublicSettings.payment_balance_disabled = true
    const { wrapper } = await open()
    expect(wrapper.find('[data-testid="billing-recharge"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="billing-buy-subscription"]').exists()).toBe(true)
  })
  it('mounts no money features and does not refresh in simple mode', async () => {
    auth.isSimpleMode = true
    const { wrapper } = await open()
    expect(wrapper.find('[data-testid="orders"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="redeem"]').exists()).toBe(false)
    expect(state.refreshUser).not.toHaveBeenCalled()
    expect(summaryAPI.getDashboardStats).not.toHaveBeenCalled()
  })
  it('retains balance on refresh failure and lets users retry', async () => {
    state.refreshUser.mockRejectedValueOnce(new Error('offline'))
    const { wrapper } = await open()
    expect(wrapper.get('[role="alert"]').text()).toBe('billing.balanceError')
    expect(wrapper.get('[data-testid="billing-balance"]').text()).toBe('$25.50')
    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(state.refreshUser).toHaveBeenCalledTimes(2)
  })
  it('persists dismissal of the shared admin billing notice across remounts', async () => {
    auth.isAdmin = true
    const first = await open()
    await first.wrapper.get('[data-testid="new-feature-badge"]').trigger('click')
    expect(first.wrapper.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    first.wrapper.unmount()
    const second = await open()
    expect(second.wrapper.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
  })
})
