import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useAnnouncementStore } from '@/stores/announcements'
import AnnouncementTicker from '../AnnouncementTicker.vue'

vi.mock('@/api', () => ({ announcementsAPI: {} }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const notice = {
  id: 1, title: 'Maintenance', content: 'Details', notify_mode: 'silent' as const,
  created_at: '2026-12-01', updated_at: '2026-12-01', show_in_header: true
}

enableAutoUnmount(afterEach)
beforeEach(() => { setActivePinia(createPinia()) })
afterEach(() => { vi.useRealTimers() })

describe('announcement ticker', () => {
  it('cycles automatically with only the announcement detail button', async () => {
    const second = { ...notice, id: 2, title: 'Pricing', content: '**Updated** [prices](/plans) <script>hidden</script>\nMore' }
    useAnnouncementStore().headerAnnouncements = [notice, second]
    const wrapper = mount(AnnouncementTicker, { global: { stubs: { Transition: true } } })
    expect(wrapper.findAll('button')).toHaveLength(1)
    expect(wrapper.get('.subject').text()).toBe('Maintenance')
    await wrapper.get('.moving').trigger('animationend')
    expect(wrapper.emitted('open')).toBeUndefined()
    expect(wrapper.get('.subject').text()).toBe('Pricing')
    expect(wrapper.get('.summary').text()).toBe('Updated prices')
    expect(wrapper.find('script, a').exists()).toBe(false)
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('open')).toEqual([[second]])
    await wrapper.get('.moving').trigger('animationend')
    expect(wrapper.get('.subject').text()).toBe('Maintenance')
  })

  it('keeps one short title still and removes it at expiry without a refresh', async () => {
    vi.useFakeTimers()
    useAnnouncementStore().headerAnnouncements = [
      { ...notice, ends_at: new Date(Date.now() + 1000).toISOString() }
    ]
    const wrapper = mount(AnnouncementTicker, { global: { stubs: { Transition: true } } })
    expect(wrapper.findAll('button')).toHaveLength(1)
    expect(wrapper.find('.moving').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(1000)
    expect(wrapper.find('button').exists()).toBe(false)
  })
})
