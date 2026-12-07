import { mount, flushPromises } from '@vue/test-utils'
import { reactive, toRefs } from 'vue'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import CustomerSidebarSummary from '../customer/CustomerSidebarSummary.vue'
import zh from '@/i18n/locales/zh'
const fixture = vi.hoisted(() => ({ auth: {} as any, summary: {} as any, refresh: vi.fn(async () => {}) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ cachedPublicSettings: { server_timezone: 'Asia/Shanghai', server_utc_offset: '+08:00' } }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => fixture.auth }))
vi.mock('@/composables/useCustomerSummary', () => ({ useCustomerSummary: () => ({ ...toRefs(fixture.summary), refresh: fixture.refresh }) }))
beforeEach(() => {
  fixture.auth = reactive({ user: { balance: 12.5 } })
  fixture.summary = reactive({ stats: null, loading: true, error: null, updatedAt: null })
  fixture.refresh.mockClear()
})
function mountCard(showPurchase = true) {
  return mount(CustomerSidebarSummary, { props: { showPurchase, purchaseLabel: '充值' }, global: { plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })], stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } } })
}
describe('shared customer sidebar summary', () => {
  it('shows unknown usage as a dash, keeps auth balance and merges into the shared refresh API', async () => {
    const wrapper = mountCard()
    expect(wrapper.get('[data-testid="sidebar-balance"]').text()).toContain('12.50')
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toBe('—')
    expect(fixture.refresh).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).not.toContain('Asia/Shanghai')
    expect(wrapper.find('a[href="/billing"]').exists()).toBe(true)
    expect(wrapper.find('button').exists()).toBe(false)
    fixture.summary.loading = false
    fixture.summary.stats = { today_actual_cost: 0 }
    fixture.summary.updatedAt = Date.now()
    await flushPromises()
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toContain('0.00')
    wrapper.unmount()
  })
  it('retains a stale snapshot on failure, exposes the retry and removes disabled purchase', async () => {
    fixture.summary = reactive({ stats: { today_actual_cost: 3.125 }, loading: false, error: 'dashboard.summaryLoadError', updatedAt: Date.now() })
    const wrapper = mountCard(false)
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toContain('3.13')
    expect(wrapper.get('[role="status"]').text()).toContain('保留上次成功结果')
    await wrapper.get('button').trigger('click')
    expect(fixture.refresh).toHaveBeenLastCalledWith(true)
    expect(wrapper.find('a[href="/purchase"]').exists()).toBe(false)
    expect(wrapper.find('a[href="/usage"]').exists()).toBe(true)
    fixture.auth.user = null
    fixture.summary.stats = null
    fixture.summary.updatedAt = null
    await flushPromises()
    expect(wrapper.get('[data-testid="sidebar-balance"]').text()).toBe('—')
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toBe('—')
    wrapper.unmount()
  })
})
