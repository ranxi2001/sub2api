import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import ChannelCostRecords from '../ChannelCostRecords.vue'
import { createChannelCostRecord, listChannelCostOptions, listChannelCostRecords } from '@/api/admin/channelCostRecords'
import zh from '@/i18n/locales/zh/profitOps'

vi.mock('@/api/admin/channelCostRecords', () => ({ createChannelCostRecord: vi.fn(), listChannelCostOptions: vi.fn(), listChannelCostRecords: vi.fn() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41 } }) }))
vi.mock('@/components/common/NewFeatureBadge.vue', () => ({ default: { template: '<span />' } }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } }))

const list = vi.mocked(listChannelCostRecords), options = vi.mocked(listChannelCostOptions), create = vi.mocked(createChannelCostRecord)
let wrapper: VueWrapper
beforeEach(() => {
  vi.resetAllMocks()
  list.mockResolvedValue({ items: [], page: 1, page_size: 20, total: 0 })
  options.mockResolvedValue([{ key: 'channel:7', name: '示例渠道', accounts: 2 }])
})
afterEach(() => wrapper?.unmount())
async function open() {
  wrapper = mount(ChannelCostRecords, { global: { plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { profitOps: zh } } })] } })
  await flushPromises()
  await wrapper.get('[data-testid="add-channel-cost"]').trigger('click')
  await flushPromises()
  return wrapper
}
async function fill() {
  await wrapper.get('[data-testid="cost-channel"]').setValue('channel:7')
  await wrapper.get('[data-testid="cost-amount"]').setValue('125.50')
}

describe('channel cost records', () => {
  it('loads account channels, defaults to CNY and current local time, saves USD and rereads the ledger', async () => {
    await open()
    expect(wrapper.get('[data-testid="cost-currency"]').element).toHaveProperty('value', 'CNY')
    const local = (wrapper.get('[data-testid="cost-time"]').element as HTMLInputElement).value
    expect(Math.abs(new Date(local).getTime() - Date.now())).toBeLessThan(5000)
    expect(wrapper.get('[data-testid="cost-channel"]').text()).toContain('示例渠道 · 2 个账号')
    await fill()
    await wrapper.get('[data-testid="cost-currency"]').setValue('USD')
    await wrapper.get('[data-testid="cost-time"]').setValue('2026-01-10T12:30:00')
    create.mockResolvedValue({ id: 1, channel_key: 'channel:7', channel_name: '示例渠道', amount: '125.50', currency: 'USD', recharged_at: '2026-01-10T12:30:00Z', created_at: '2026-01-10T12:30:00Z' })
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ channel_key: 'channel:7', amount: '125.50', currency: 'USD', recharged_at: new Date('2026-01-10T12:30:00').toISOString() }))
    expect(list).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('充值记录已保存')
    expect(wrapper.find('form').exists()).toBe(false)
  })
  it.each(['0', '-1', '1.001', '1e3', '1000000000000'])('rejects invalid amount %s before writing', async amount => {
    await open(); await fill()
    await wrapper.get('[data-testid="cost-amount"]').setValue(amount)
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(create).not.toHaveBeenCalled()
    expect(wrapper.get('[role="alert"]').text()).toContain('最多两位小数')
  })
  it('retries the identical request after an ambiguous network failure', async () => {
    await open(); await fill()
    create.mockRejectedValue(new Error('connection lost'))
    await wrapper.get('form').trigger('submit'); await flushPromises()
    const draft = { ...create.mock.calls[0][0] }
    expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(create.mock.calls[1][0]).toEqual(draft)
    expect(wrapper.text()).not.toContain('充值记录已保存')
  })
  it('distinguishes a failed list from an empty ledger', async () => {
    list.mockRejectedValue(new Error('offline'))
    await open()
    expect(wrapper.text()).toContain('读取充值记录失败')
    expect(wrapper.text()).not.toContain('暂无渠道成本记录')
  })
  it('prevents a second submission while the first is in flight', async () => {
    await open(); await fill()
    create.mockImplementation(() => new Promise(() => {}))
    await wrapper.get('form').trigger('submit')
    await wrapper.get('form').trigger('submit')
    expect(create).toHaveBeenCalledTimes(1)
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  })
  it('allows correcting a rejected draft after the channel list changes', async () => {
    await open(); await fill()
    create.mockRejectedValue({ status: 400 })
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(wrapper.get('fieldset').attributes('disabled')).toBeUndefined()
    expect(options).toHaveBeenCalledTimes(2)
  })
  it('keeps channel loading errors visible and blocks an empty selection', async () => {
    options.mockRejectedValue(new Error('offline'))
    await open()
    expect(wrapper.text()).toContain('渠道列表读取失败')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    expect(create).not.toHaveBeenCalled()
  })
})
