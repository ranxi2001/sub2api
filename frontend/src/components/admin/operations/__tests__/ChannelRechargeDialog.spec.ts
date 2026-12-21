import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import Dialog from '../ChannelRechargeDialog.vue'
import { createChannelCostRecord } from '@/api/admin/channelCostRecords'
import zh from '@/i18n/locales/zh/profitOps'
vi.mock('@/api/admin/channelCostRecords', () => ({
  CHANNEL_PAYMENT_METHODS: ['wechat', 'alipay', 'binance', 'okx'],
  createChannelCostRecord: vi.fn(),
}))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } }))
const create = vi.mocked(createChannelCostRecord)
const open = () => mount(Dialog, { props: { show: true, channel: { id: 'manual-example7', name: '渠道七' } }, global: { plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { profitOps: zh } } })] } })
beforeEach(() => vi.resetAllMocks())
it.each(['wechat', 'alipay', 'binance', 'okx'])('fixes the clicked channel and saves method %s with editable time', async method => {
  const w = open()
  expect(w.get('[data-testid="recharge-channel-name"]').attributes('readonly')).toBeDefined()
  expect((w.get('[data-testid="recharge-channel-name"]').element as HTMLInputElement).value).toBe('渠道七')
  const initial = (w.get('[data-testid="recharge-time"]').element as HTMLInputElement).value
  expect(Math.abs(new Date(initial).getTime() - Date.now())).toBeLessThan(5000)
  await w.get('[data-testid="recharge-amount"]').setValue('123.45')
  await w.get('[data-testid="recharge-currency"]').setValue('USD')
  await w.get('[data-testid="recharge-method"]').setValue(method)
  await w.get('[data-testid="recharge-time"]').setValue('2026-01-10T12:30:00')
  create.mockResolvedValue({ id: 1, channel_id: 'manual-example7', channel_name: '渠道七', amount: '123.45', currency: 'USD', payment_method: method as 'wechat', recharged_at: '2026-01-10T12:30:00Z', created_at: '2026-01-10T12:30:00Z' })
  await w.get('form').trigger('submit'); await flushPromises()
  expect(create).toHaveBeenCalledWith('manual-example7', expect.objectContaining({ amount: '123.45', currency: 'USD', payment_method: method, recharged_at: new Date('2026-01-10T12:30:00').toISOString() }))
  expect(create.mock.calls[0][1]).not.toHaveProperty('channel_name')
  expect(w.emitted('saved')).toHaveLength(1)
  w.unmount()
})
it('keeps the request and channel fixed after an uncertain save, including reopen', async () => {
  const w = open()
  create.mockRejectedValue(new Error('network'))
  await w.get('[data-testid="recharge-amount"]').setValue('100')
  await w.get('form').trigger('submit'); await flushPromises()
  const first = create.mock.calls[0]
  await w.setProps({ show: false }); await w.setProps({ show: true })
  expect(w.get('fieldset').attributes('disabled')).toBeDefined()
  await w.get('form').trigger('submit'); await flushPromises()
  expect(create.mock.calls[1]).toEqual(first)
  expect(w.emitted('saved')).toBeUndefined()
  w.unmount()
})
