import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import GroupFailoverSettings from './GroupFailoverSettings.vue'

const render = (modelValue = false, multiGroupEnabled = true, locale = 'en') => mount(GroupFailoverSettings, {
  props: { modelValue, multiGroupEnabled },
  global: { plugins: [createPinia(), createI18n({ legacy: false, locale, messages: {} })] },
})

describe('GroupFailoverSettings', () => {
  it('shows the restricted default-off behavior and emits the saved preference', async () => {
    const wrapper = render()
    expect(wrapper.text()).toContain('Off by default')
    expect(wrapper.text()).toContain('HTTP POST /v1/responses')
    expect(wrapper.text()).toContain('keep existing same-account retries and in-group account switching first')
    expect(wrapper.text()).toContain('No cross-group retry after client headers, SSE or keepalives')
    expect(wrapper.text()).toContain('Only groups bound to the current key and still authorized')
    expect(wrapper.text()).toContain('last successful group and account for one hour')
    expect(wrapper.text()).toContain('upstream cache hits are not guaranteed')
    const toggle = wrapper.get('[role="switch"]')
    expect(toggle.attributes('aria-checked')).toBe('false')
    await toggle.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[true]])
  })

  it('retains but disables the preference while multi-group binding is off', async () => {
    const wrapper = render(true, false)
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    expect(wrapper.get('[role="switch"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="status"]').text()).toContain('retained but inactive')
    await wrapper.get('[role="switch"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('describes the same limited scope in Chinese', () => {
    const wrapper = render(false, true, 'zh-CN')
    expect(wrapper.text()).toContain('默认关闭')
    expect(wrapper.text()).toContain('先执行原有组内重试和账号轮换')
    expect(wrapper.text()).toContain('可能重复执行并产生额外上游费用')
    expect(wrapper.text()).toContain('部分用量或资金不确定时停止')
    expect(wrapper.text()).toContain('成功续期一小时')
    expect(wrapper.text()).toContain('原组恢复不主动切回')
  })
})
