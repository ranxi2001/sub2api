import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import OpsSideTabs from '../OpsSideTabs.vue'

describe('OpsSideTabs', () => {
  it.each([
    { props: {}, id: 'ops-tab-costs', panel: 'ops-panel-costs' },
    { props: { idPrefix: 'lb' }, id: 'lb-tab-costs', panel: 'lb-panel-costs' },
  ])('links $id to $panel', ({ props, id, panel }) => {
    const wrapper = mount(OpsSideTabs, {
      props: { ...props, modelValue: 'costs', items: [{ key: 'costs', label: 'Costs' }] },
    })
    const tab = wrapper.get('[role="tab"]')
    expect(tab.attributes('id')).toBe(id)
    expect(tab.attributes('aria-controls')).toBe(panel)
  })

  it('renders items and positive badges and emits the selected key', async () => {
    const wrapper = mount(OpsSideTabs, {
      props: {
        modelValue: 'overview',
        items: [
          { key: 'overview', label: 'Overview' },
          { key: 'tasks', label: 'Tasks', badge: 3, testid: 'tasks-button' },
          { key: 'empty', label: 'Empty', badge: 0 },
        ],
      },
    })

    expect(wrapper.text()).toContain('Overview')
    expect(wrapper.text()).toContain('Tasks')
    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs).toHaveLength(3)
    expect(tabs.map(tab => tab.attributes('aria-label'))).toEqual(['Overview', 'Tasks', 'Empty'])
    expect(tabs.map(tab => tab.attributes('data-testid'))).toEqual([undefined, 'tasks-button', undefined])
    expect(wrapper.find('[role="tablist"]').attributes('aria-label')).toBeUndefined()
    expect(wrapper.findAll('span').some(span => span.text() === '3')).toBe(true)
    expect(wrapper.findAll('span').some(span => span.text() === '0')).toBe(false)

    await wrapper.findAll('[role="tab"]')[1].trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['tasks']])
  })
})
