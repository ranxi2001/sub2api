import { mount } from '@vue/test-utils'
import { describe, it, expect, vi } from 'vitest'
import type { AdminUser } from '@/types'
import UserLiveUsageCell from '../UserLiveUsageCell.vue'
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const render = (rpm: number | null | undefined, limit: number) => mount(UserLiveUsageCell, {
  props: { user: { current_concurrency: 2, concurrency: 10, current_rpm: rpm, rpm_limit: limit } as AdminUser }
})
describe('UserLiveUsageCell', () => {
  it('keeps failed concurrency reads unknown while preserving legacy numeric responses', async () => {
    const wrapper = render(0, 0)
    await wrapper.setProps({ user: { ...wrapper.props('user'), current_concurrency: 0, concurrency_available: false } })
    expect(wrapper.findComponent({ name: 'UserConcurrencyCell' }).exists()).toBe(false)
    expect(wrapper.text()).toContain('—')
    await wrapper.setProps({ user: { ...wrapper.props('user'), concurrency_available: true } })
    expect(wrapper.findComponent({ name: 'UserConcurrencyCell' }).exists()).toBe(true)
    expect(render(0, 0).findComponent({ name: 'UserConcurrencyCell' }).exists()).toBe(true)
  })
  it('shows actual zero and over-limit counts', () => {
    expect(render(0, 60).text()).toContain('0 / 60')
    const over = render(61, 60)
    expect(over.text()).toContain('61 / 60')
    expect(over.find('.text-red-600').exists()).toBe(true)
  })
  it('shows both zero limits as unlimited while retaining counts', async () => {
    const wrapper = render(18, 0)
    await wrapper.setProps({ user: { ...wrapper.props('user'), concurrency: 0, current_concurrency: 3 } })
    expect(wrapper.text()).toMatch(/3\s*\/\s*∞/)
    expect(wrapper.text()).toContain('18 / ∞')
  })
  it('shows unlimited usage and keeps unavailable RPM distinct from zero', () => {
    expect(render(12, 0).text()).toContain('12 / ∞')
    expect(render(0, 0).text()).toContain('0 / ∞')
    expect(render(null, 0).text()).toContain('— / ∞')
    expect(render(null, 60).text()).toContain('— / 60')
    expect(render(undefined, 60).text()).toContain('— / 60')
  })
  it('shows dated stale samples, then removes expired values even without another response', async () => {
    const now = Date.UTC(2026, 11, 6, 0, 0, 0)
    const metric = { value: 4, sampled_at: new Date(now).toISOString(), stale: false }
    const wrapper = render(null, 60)
    await wrapper.setProps({ now, user: { ...wrapper.props('user'), live_usage: { concurrency: metric, rpm: metric, refreshing: false } } })
    expect(wrapper.text()).toContain('admin.users.liveUsageCached')
    expect(wrapper.text()).toContain('4 / 60')
    await wrapper.setProps({ now: now + 16_000 })
    expect(wrapper.text()).toContain('admin.users.liveUsageStale')
    await wrapper.setProps({ now: now + 60_000 })
    expect(wrapper.text()).toContain('admin.users.liveUsageUnavailable')
    expect(wrapper.text()).toContain('— / 60')
    expect(wrapper.findComponent({ name: 'UserConcurrencyCell' }).exists()).toBe(false)
  })
  it('keeps cold snapshots unknown rather than showing a measured zero', async () => {
    const wrapper = render(0, 60)
    const metric = { value: null, sampled_at: null, stale: false }
    await wrapper.setProps({ user: { ...wrapper.props('user'), live_usage: { concurrency: metric, rpm: metric, refreshing: true } } })
    expect(wrapper.text()).toContain('admin.users.liveUsagePending')
    expect(wrapper.text()).toContain('— / 60')
    expect(wrapper.text()).not.toContain('0 / 60')
  })

})
