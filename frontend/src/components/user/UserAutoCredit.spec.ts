import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import UserAutoCredit from './UserAutoCredit.vue'
import { getMyAutoCredit, type UserAutoCreditState } from '@/api/autoCredit'
import zh from '@/i18n/locales/zh/autoCredit'
import en from '@/i18n/locales/en/autoCredit'

vi.mock('@/api/autoCredit', () => ({ getMyAutoCredit: vi.fn() }))
const getCredit = vi.mocked(getMyAutoCredit)
const empty: UserAutoCreditState = { enabled: false, outstanding: '0.00000000', entries: [], has_more: false, next_before_id: 0 }
const entry = (id: number, status: 'pending' | 'settled' = 'pending') => ({
  id, amount: '100.00000001', status, created_at: '2026-12-01T00:00:00Z', settled_at: null
})
const wrappers: ReturnType<typeof mount>[] = []
function render(showHistory = false, locale = 'zh') {
  const wrapper = mount(UserAutoCredit, {
    props: { showHistory },
    global: { plugins: [createI18n({ legacy: false, locale, messages: { zh: { autoCredit: zh }, en: { autoCredit: en } } })] }
  })
  wrappers.push(wrapper)
  return wrapper
}
beforeEach(() => { getCredit.mockReset(); getCredit.mockResolvedValue(empty) })
afterEach(() => { wrappers.splice(0).forEach(w => w.unmount()) })

describe('customer auto-credit view', () => {
  it('hides the feature for an ordinary customer without credit configuration or history', async () => {
    const wrapper = render(true)
    await flushPromises()
    expect(getCredit).toHaveBeenCalledWith(0)
    expect(wrapper.find('[data-testid="user-auto-credit"]').exists()).toBe(false)
  })

  it('shows zero payable for an enabled VIP and hides the ledger in the profile balance slot', async () => {
    getCredit.mockResolvedValue({ ...empty, enabled: true })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('待付款: $0.00')
    expect(wrapper.text()).not.toContain('垫付充值记录')
    expect(wrapper.find('ul').exists()).toBe(false)
  })

  it.each(['zh', 'en'])('shows precise pending and paid top-ups in %s, including a disabled former VIP', async (locale) => {
    getCredit.mockResolvedValue({ ...empty, outstanding: '100.00000001', entries: [entry(2), entry(1, 'settled')] })
    const wrapper = render(true, locale)
    await flushPromises()
    expect(wrapper.text()).toContain('$100.00000001')
    expect(wrapper.text()).toContain(locale === 'zh' ? '垫付充值（待付）' : 'Advance top-up (unpaid)')
    expect(wrapper.text()).toContain(locale === 'zh' ? '垫付充值（已付）' : 'Advance top-up (paid)')
    expect(wrapper.findAll('[data-testid="auto-credit-entry"]')).toHaveLength(2)
    expect(wrapper.find('input').exists()).toBe(false)
  })

  it('keeps sub-cent debt visible and reloads settlement without changing the account balance', async () => {
    getCredit.mockResolvedValue({ ...empty, enabled: true, outstanding: '0.00000001', entries: [entry(1)] })
    const wrapper = render(true)
    await flushPromises()
    expect(wrapper.text()).toContain('待付款: $0.00000001')
    getCredit.mockResolvedValue({ ...empty, enabled: true, entries: [entry(1, 'settled')] })
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('待付款: $0.00')
    expect(wrapper.text()).toContain('垫付充值（已付）')
    expect(wrapper.text()).not.toContain('垫付充值（待付）')
  })

  it('preserves entries on a failed next page and retries the same cursor', async () => {
    getCredit.mockResolvedValue({ ...empty, enabled: true, entries: [entry(2)], has_more: true, next_before_id: 2 })
    const wrapper = render(true)
    await flushPromises()
    getCredit.mockRejectedValueOnce(new Error('unavailable'))
    await wrapper.findAll('button').find(b => b.text() === '加载更早记录')!.trigger('click')
    await flushPromises()
    expect(getCredit).toHaveBeenLastCalledWith(2)
    expect(wrapper.findAll('[data-testid="auto-credit-entry"]')).toHaveLength(1)
    expect(wrapper.get('[role="alert"]').text()).toContain('待付款信息加载失败')
    getCredit.mockResolvedValue({ ...empty, enabled: true, entries: [entry(1, 'settled')] })
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(getCredit).toHaveBeenLastCalledWith(2)
    expect(wrapper.findAll('[data-testid="auto-credit-entry"]')).toHaveLength(2)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('加载更早记录')
  })

  it('reports a failed first load without inventing a zero payable amount', async () => {
    getCredit.mockRejectedValue(new Error('unavailable'))
    const wrapper = render()
    await flushPromises()
    expect(wrapper.get('[role="alert"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="auto-credit-outstanding"]').exists()).toBe(false)
  })
})
