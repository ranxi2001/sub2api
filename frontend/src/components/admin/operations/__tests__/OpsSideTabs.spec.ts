import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import OpsSideTabs from '../OpsSideTabs.vue'

describe('OpsSideTabs', () => {
  it('renders items and positive badges and emits the selected key', async () => {
    const wrapper = mount(OpsSideTabs, {
      props: {
        modelValue: 'overview',
        items: [
          { key: 'overview', label: 'Overview' },
          { key: 'tasks', label: 'Tasks', badge: 3 },
          { key: 'empty', label: 'Empty', badge: 0 },
        ],
      },
    })

    expect(wrapper.text()).toContain('Overview')
    expect(wrapper.text()).toContain('Tasks')
    expect(wrapper.findAll('[role="tab"]')).toHaveLength(3)
    expect(wrapper.find('[role="tablist"]').attributes('aria-label')).toBeUndefined()
    expect(wrapper.findAll('span').some(span => span.text() === '3')).toBe(true)
    expect(wrapper.findAll('span').some(span => span.text() === '0')).toBe(false)

    await wrapper.findAll('[role="tab"]')[1].trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['tasks']])
  })
})
