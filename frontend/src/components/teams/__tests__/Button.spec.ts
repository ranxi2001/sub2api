import { mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { describe, expect, it } from 'vitest'
import Button from '../Button.vue'

describe('team navigation button', () => {
  it('opens the team workspace and preserves click handlers', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/teams/7', component: { template: '<div />' } },
    ] })
    await router.push('/')
    await router.isReady()
    const wrapper = mount(Button, { props: { to: '/teams/7', label: 'Workspace' }, global: { plugins: [router] } })
    expect(wrapper.get('a').attributes('href')).toBe('/teams/7')
    await wrapper.get('a').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))
    expect(router.currentRoute.value.path).toBe('/teams/7')
    expect(wrapper.emitted('click')).toHaveLength(1)
    wrapper.unmount()
  })

  it.each([{ disabled: true }, { loading: true }])('does not navigate while unavailable: %o', unavailable => {
    const wrapper = mount(Button, { props: { ...unavailable, to: '/teams/7', label: 'Workspace' } })
    expect(wrapper.find('a').exists()).toBe(false)
    expect(wrapper.get('button').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })
})
