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

  it.each([
    ['Home', 'records', 'settings'],
    ['End', 'settings', 'records'],
    ['ArrowLeft', 'settings', 'records'],
    ['ArrowRight', 'records', 'settings'],
    ['ArrowUp', 'settings', 'records'],
    ['ArrowDown', 'records', 'settings'],
  ])('moves focus and requests selection on %s', async (key, from, to) => {
    const items = [
      { key: 'settings', label: 'Settings' },
      { key: 'records', label: 'Records' },
    ]
    const wrapper = mount(OpsSideTabs, { attachTo: document.body, props: { items, modelValue: from } })
    try {
      const tabs = wrapper.findAll('[role="tab"]')
      const fromIndex = items.findIndex(item => item.key === from)
      const toIndex = items.findIndex(item => item.key === to)
      expect(tabs.map(tab => tab.attributes('tabindex'))).toEqual(items.map(item => (item.key === from ? '0' : '-1')))
      await tabs[fromIndex].trigger('keydown', { key })
      expect(wrapper.emitted('update:modelValue')).toEqual([[to]])
      expect(document.activeElement).toBe(tabs[toIndex].element)
    } finally {
      wrapper.unmount()
    }
  })
})
