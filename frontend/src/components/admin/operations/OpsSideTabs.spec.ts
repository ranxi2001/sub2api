import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import OpsSideTabs from './OpsSideTabs.vue'

const items = [
  { key: 'pools', label: 'Pools', icon: 'gift' as const },
  { key: 'records', label: 'Records', badge: 3 },
]

describe('OpsSideTabs', () => {
  it('renders items, active state, badge and slot content', () => {
    const wrapper = mount(OpsSideTabs, {
      props: { items, modelValue: 'records' },
      slots: { default: '<p>History content</p>' },
      global: { stubs: { Icon: true } },
    })

    expect(wrapper.text()).toContain('Pools')
    expect(wrapper.text()).toContain('Records')
    expect(wrapper.text()).toContain('3')
    expect(wrapper.text()).toContain('History content')
    expect(wrapper.findAll('button')[1].attributes('aria-current')).toBe('page')
  })

  it('emits the selected key when an item is clicked', async () => {
    const wrapper = mount(OpsSideTabs, {
      props: { items, modelValue: 'pools' },
      global: { stubs: { Icon: true } },
    })

    await wrapper.findAll('button')[1].trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['records']])
  })
})
