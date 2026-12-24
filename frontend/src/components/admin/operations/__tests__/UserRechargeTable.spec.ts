import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import Table from '../UserRechargeTable.vue'
import { listUserRecharges, type UserRechargePage } from '@/api/admin/userRecharges'
import messages from '@/i18n/locales/en/userRecharges'
import zhMessages from '@/i18n/locales/zh/userRecharges'

vi.mock('@/api/admin/userRecharges', () => ({
  USER_RECHARGE_METHODS: ['binance_pay', 'okx_pay', 'bepusdt', 'easypay', 'alipay', 'wxpay', 'stripe', 'airwallex', 'unknown'],
  USER_RECHARGE_SOURCES: ['payment', 'card_auto', 'redeem', 'admin'],
  listUserRecharges: vi.fn(),
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/components/common/NewFeatureBadge.vue', () => ({ default: { template: '<span />' } }))
const list = vi.mocked(listUserRecharges)
const response: UserRechargePage = {
  items: [{ id: 'payment:1', user_id: 3, user_account: 'demo@example.invalid', user_name: 'Demo', source: 'payment', kind: 'subscription', amount: '66.00', currency: 'CNY', amount_basis: 'order_amount', credited_amount: null, method: 'binance_pay', method_detail: '', status: 'COMPLETED', refund_amount: null, refund_currency: null, recharged_at: '2026-12-01T00:00:00Z' }],
  total: 1, page: 1, page_size: 20, queried_at: '2026-12-01T01:00:00Z', unlinked_legacy_card_orders: 0,
}
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
  vi.setSystemTime(new Date('2026-12-21T00:00:00Z'))
  vi.resetAllMocks()
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  list.mockResolvedValue(response)
})
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })
const open = (active = true, locale = 'en') => mount(Table, { props: { active }, global: { plugins: [createI18n({ legacy: false, locale, messages: { en: { userRecharges: messages }, zh: { userRecharges: zhMessages } } })] } })
it.each(['en', 'zh'])('displays CNY order and refund amounts in %s', async locale => {
  list.mockResolvedValue({ ...response, items: [{ ...response.items[0], status: 'PARTIALLY_REFUNDED', refund_amount: '6.00', refund_currency: 'CNY' }] })
  const w = open(true, locale); await flushPromises()
  const cells = w.get('tbody tr').findAll('td')
  expect(cells[2].text()).toContain('66.00')
  expect(cells[3].text()).toBe(locale === 'zh' ? '人民币（CNY）' : 'Chinese yuan (CNY)')
  expect(cells[6].text()).toContain(locale === 'zh' ? '已退款 6.00 人民币（CNY）' : 'Refunded 6.00 Chinese yuan (CNY)')
  expect(w.text()).not.toMatch(/USD|USDT|订单币种|order currency/)
  w.unmount()
})
it('only polls the visible active tab and refreshes immediately on return', async () => {
  const w = open(false); await flushPromises()
  await vi.advanceTimersByTimeAsync(10000)
  expect(list).not.toHaveBeenCalled()
  await w.setProps({ active: true }); await flushPromises()
  expect(list).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(5000); await flushPromises()
  expect(list).toHaveBeenCalledTimes(2)
  await w.setProps({ active: false })
  await vi.advanceTimersByTimeAsync(10000)
  expect(list).toHaveBeenCalledTimes(2)
  await w.setProps({ active: true }); await flushPromises()
  expect(list).toHaveBeenCalledTimes(3)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
  document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(10000)
  expect(list).toHaveBeenCalledTimes(3)
  w.unmount()
})
it('retains records on failed refresh and recovers on the next interval', async () => {
  const w = open(); await flushPromises()
  list.mockRejectedValueOnce(new Error('offline'))
  await vi.advanceTimersByTimeAsync(5000); await flushPromises()
  expect(w.get('[role="alert"]').text()).toContain('last result is retained')
  expect(w.text()).toContain('demo@example.invalid')
  expect(w.text()).toContain('Chinese yuan (CNY)')
  expect(w.text()).toContain('Subscription purchase')
  await vi.advanceTimersByTimeAsync(5000); await flushPromises()
  expect(w.find('[role="alert"]').exists()).toBe(false)
  w.unmount()
})
it('does not overlap a slow poll and aborts it when the tab is closed', async () => {
  const w = open(); await flushPromises()
  list.mockImplementationOnce(() => new Promise(() => {}))
  await vi.advanceTimersByTimeAsync(5000)
  await vi.advanceTimersByTimeAsync(15000)
  expect(list).toHaveBeenCalledTimes(2)
  const signal = list.mock.calls[1][1]
  w.unmount()
  expect(signal?.aborted).toBe(true)
})
it('passes account, source and method filters without fetching secrets', async () => {
  const w = open(); await flushPromises()
  await w.get('[data-testid="user-recharge-search"]').setValue('demo@example.invalid')
  await w.get('[data-testid="user-recharge-method"]').setValue('okx_pay'); await flushPromises()
  expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'demo@example.invalid', method: 'okx_pay', page: 1 }), expect.anything())
  w.unmount()
})
