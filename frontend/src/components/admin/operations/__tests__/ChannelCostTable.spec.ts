import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import Table from '../ChannelCostTable.vue'
import { listChannelCostRecords, type ChannelCostPage } from '@/api/admin/channelCostRecords'
import zh from '@/i18n/locales/zh/profitOps'
vi.mock('@/api/admin/channelCostRecords', () => ({
  CHANNEL_PAYMENT_METHODS: ['wechat', 'alipay', 'binance', 'okx'],
  listChannelCostRecords: vi.fn(),
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/components/common/NewFeatureBadge.vue', () => ({ default: { template: '<span />' } }))
const list = vi.mocked(listChannelCostRecords)
const data: ChannelCostPage = { channels: [{ id: 7, name: '渠道七' }, { id: 8, name: '渠道八' }], items: [], total: 0, page: 1, page_size: 20 }
const open = () => mount(Table, { global: { plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { profitOps: zh } } })] } })
beforeEach(() => { vi.resetAllMocks(); list.mockResolvedValue(data) })
it('sends combined filters to the server and resets pagination', async () => {
  const w = open(); await flushPromises()
  await w.get('[data-testid="cost-filter-channel"]').setValue(7); await flushPromises()
  await w.get('[data-testid="cost-filter-method"]').setValue('okx'); await flushPromises()
  expect(list).toHaveBeenLastCalledWith({ channel_id: 7, payment_method: 'okx', page: 1 }, expect.anything())
  await w.vm.showChannel(8); await flushPromises()
  expect(list).toHaveBeenLastCalledWith({ channel_id: 8, payment_method: '', page: 1 }, expect.anything())
  w.unmount()
})
it('ignores an older response after the user changes filters', async () => {
  const w = open(); await flushPromises()
  let resolve!: (data: ChannelCostPage) => void
  list.mockImplementationOnce(() => new Promise(done => { resolve = done }))
  await w.get('[data-testid="cost-filter-channel"]').setValue(7)
  list.mockResolvedValueOnce({ ...data, total: 0 })
  await w.get('[data-testid="cost-filter-method"]').setValue('alipay'); await flushPromises()
  resolve({ ...data, total: 99 }); await flushPromises()
  expect(w.text()).toContain('共 0 条')
  expect(w.text()).not.toContain('99')
  w.unmount()
})
