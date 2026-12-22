import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import PelicanSelfWorks from '../PelicanSelfWorks.vue'

const self = vi.hoisted(() => ({ grouped: vi.fn(), list: vi.fn(), setPublic: vi.fn(), item: vi.fn() }))
vi.mock('@/api/pelicanSelf', () => ({ pelicanSelf: self, SELF_PAGE_SIZE: 5 }))
vi.mock('@/api/pelicanShowcase', () => ({ getShowcaseItem: vi.fn() }))
vi.mock('@/utils/format', () => ({ formatRelativeTime: () => '', formatDateTimeToMinute: () => '' }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

function mountWorks(scope: 'user' | 'mine') {
  return mount(PelicanSelfWorks, {
    props: { scope },
    global: { stubs: {
      BaseDialog: { props: ['show'], template: '<div v-if="show"><slot/><slot name="footer"/></div>' },
      PelicanShowcaseRow: { template: '<div><slot/></div>' },
      PelicanShowcaseCard: { template: '<article><button @click="$emit(\'open\')">Preview</button><slot/></article>' },
      PelicanArtworkPreview: true, PlatformIcon: true, ConfirmDialog: true, Icon: true,
    } },
  })
}

const work = { id: 7, group_id: 2, group_name: 'B', platform: 'openai', group_count: 2, generated_at: new Date().toISOString() }

describe('Pelican user artwork', () => {
  it('keeps each group independent when switching and loading more', async () => {
    self.grouped.mockResolvedValueOnce([work, { ...work, id: 8, group_id: 3, group_name: 'C', group_count: 1 }])
      .mockResolvedValueOnce([{ ...work, id: 6 }])
    const wrapper = mountWorks('user')
    await flushPromises()
    expect(wrapper.findAll('[data-testid^="showcase-group-"]')).toHaveLength(2)
    expect(wrapper.find('input[type="search"]').exists()).toBe(false)
    await wrapper.get('[data-testid="showcase-tab-2"]').trigger('click')
    expect(wrapper.find('[data-testid="self-work-8"]').exists()).toBe(false)
    await wrapper.get('[data-testid="self-more-2"]').trigger('click')
    await flushPromises()
    expect(self.grouped).toHaveBeenLastCalledWith('user', 2, 2)
    expect(wrapper.findAll('article')).toHaveLength(2)
    expect(wrapper.find('[data-testid="self-more-2"]').exists()).toBe(false)
    await wrapper.get('[data-testid="showcase-tab-all"]').trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(3)
    expect(wrapper.find('[data-testid="self-visibility"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps older records visible while a new test completes', async () => {
    vi.useFakeTimers()
    const recent = { ...work, private: { status: 'running', cost: null } }
    self.grouped.mockResolvedValueOnce([recent]).mockResolvedValueOnce([{ ...work, id: 6 }])
      .mockResolvedValueOnce([{ ...work, private: { status: 'success', personal: true, cost: 0.02 } }])
    const wrapper = mountWorks('mine')
    try {
      await flushPromises()
      await wrapper.get('[data-testid="self-more-2"]').trigger('click')
      await vi.advanceTimersByTimeAsync(3000)
      expect(wrapper.get('[data-testid="self-work-7"]').text()).toContain('onlyMe')
      expect(wrapper.findAll('article')).toHaveLength(2)
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('changes only the selected record after the server accepts a visibility change', async () => {
    self.grouped.mockResolvedValue([{ ...work, private: { status: 'success', personal: true, cost: 0.1 } }])
    self.item.mockResolvedValue({ response_text: '<svg />' })
    self.setPublic.mockRejectedValueOnce(new Error('denied')).mockResolvedValue(undefined)
    const wrapper = mountWorks('mine')
    await flushPromises()
    expect(self.grouped).toHaveBeenLastCalledWith('mine')
    expect(wrapper.find('input[type="search"]').exists()).toBe(false)
    await wrapper.get('article button').trigger('click')
    await flushPromises()
    const toggle = wrapper.get('[data-testid="self-visibility"]')
    await toggle.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('visibilityError')
    expect(toggle.attributes('aria-checked')).toBe('false')
    for (const value of [true, false]) {
      await toggle.trigger('click')
      await flushPromises()
      expect(self.setPublic).toHaveBeenLastCalledWith(7, value)
      expect(wrapper.get('article').text()).toContain(value ? 'published' : 'onlyMe')
      expect(toggle.attributes('aria-checked')).toBe(String(value))
    }
    wrapper.unmount()
  })
})
