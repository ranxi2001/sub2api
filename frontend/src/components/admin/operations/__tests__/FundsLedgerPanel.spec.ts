import { mount, flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import Panel from '../FundsLedgerPanel.vue'
import { readFundsLedger, type FundsLedgerSnapshot } from '@/api/admin/fundsLedger'
import fundsLedger from '@/i18n/locales/en/fundsLedger'
import profitOps from '@/i18n/locales/en/profitOps'
vi.mock('@/api/admin/fundsLedger', () => ({ readFundsLedger: vi.fn() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/components/common/NewFeatureBadge.vue', () => ({ default: { template: '<span />' } }))
const read = vi.mocked(readFundsLedger)
const base: FundsLedgerSnapshot = {
 from: '2026-12-01T00:00:00Z', until: '2026-12-20T00:00:00Z', queried_at: '2026-12-21T00:00:00Z', currency: 'CNY',
 summary: { income: '100.00000000', cost: '70.00000000', profit: '30.00000000', margin: '30.00000000', complete: true, unknown_income: 0, book_value_income: 1, refunded_orders: 0 },
 income: { items: [], total: 40, page: 1, page_size: 20 }, costs: { items: [], total: 50, page: 1, page_size: 20 }, unlinked_legacy_card_orders: 0,
}
const open = () => mount(Panel, { global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { fundsLedger, profitOps } } })] } })
beforeEach(() => {
 vi.resetAllMocks()
 read.mockImplementation(async query => ({ ...base, from: query.from, until: query.until, income: { ...base.income, page: query.income_page }, costs: { ...base.costs, page: query.cost_page } }))
})
it('uses CNY only and keeps whole-period totals when income and costs paginate independently', async () => {
 const w = open(); await flushPromises()
 expect(w.findAll('[data-rate]')).toHaveLength(0)
 expect(w.get('[data-summary="profit"]').text()).toContain('30.00')
 expect(w.get('[data-summary="margin"]').text()).toBe('30.00%')
 const initial = read.mock.calls[0][0]
 expect(initial).not.toHaveProperty('rates')
 expect(initial).not.toHaveProperty('currency')
 await w.get('[data-testid="funds-income"]').findAll('button').at(-1)!.trigger('click'); await flushPromises()
 expect(read).toHaveBeenLastCalledWith({ ...initial, income_page: 2 }, expect.anything())
 expect(w.get('[data-summary="profit"]').text()).toContain('30.00')
 await w.get('[data-testid="funds-costs"]').findAll('button').at(-1)!.trigger('click'); await flushPromises()
 expect(read).toHaveBeenLastCalledWith({ ...initial, income_page: 2, cost_page: 2 }, expect.anything())
 w.unmount()
})
it('rejects reversed dates before fetching and does not invent a zero-income margin', async () => {
 read.mockResolvedValue({ ...base, summary: { ...base.summary, income: '0', cost: '5', profit: '-5', margin: null } })
 const w = open(); await flushPromises()
 expect(w.get('[data-summary="margin"]').text()).toBe('—')
 expect(w.get('[data-summary="profit"]').text()).toContain('-5.00')
 await w.get('[data-testid="funds-from"]').setValue('2026-12-21T12:00')
 await w.get('[data-testid="funds-until"]').setValue('2026-12-20T12:00')
 await w.get('form').trigger('submit'); await flushPromises()
 expect(read).toHaveBeenCalledTimes(1)
 expect(w.get('[role="alert"]').text()).toContain('end time after the start')
 w.unmount()
})

afterEach(() => vi.useRealTimers())
it.each([
 ['today', [2027, 0, 6, 0, 0, 0], [2027, 0, 6, 12, 34, 56]],
 ['yesterday', [2027, 0, 5, 0, 0, 0], [2027, 0, 6, 0, 0, 0]],
 ['thisWeek', [2027, 0, 4, 0, 0, 0], [2027, 0, 6, 12, 34, 56]],
 ['lastWeek', [2026, 11, 28, 0, 0, 0], [2027, 0, 4, 0, 0, 0]],
 ['last24h', [2027, 0, 5, 12, 34, 56], [2027, 0, 6, 12, 34, 56]],
 ['last48h', [2027, 0, 4, 12, 34, 56], [2027, 0, 6, 12, 34, 56]],
 ['thisMonth', [2027, 0, 1, 0, 0, 0], [2027, 0, 6, 12, 34, 56]],
 ['lastMonth', [2026, 11, 1, 0, 0, 0], [2027, 0, 1, 0, 0, 0]],
] as const)('applies %s with local calendar boundaries and resets both detail pages', async (preset, start, end) => {
 vi.useFakeTimers({ toFake: ['Date'] })
 vi.setSystemTime(new Date(2027, 0, 6, 12, 34, 56))
 const w = open(); await flushPromises()
 await w.get('[data-testid="funds-' + preset + '"]').trigger('click'); await flushPromises()
 expect(read).toHaveBeenLastCalledWith(expect.objectContaining({
  from: new Date(...start).toISOString(), until: new Date(...end).toISOString(),
  income_page: 1, cost_page: 1,
 }), expect.anything())
 w.unmount()
})
