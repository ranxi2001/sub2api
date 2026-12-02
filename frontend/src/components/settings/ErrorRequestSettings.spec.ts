import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import ErrorRequestSettings from './ErrorRequestSettings.vue'
import zh from '@/i18n/locales/zh/errorInsights'

describe('ErrorRequestSettings', () => {
  it('offers hide and collapse and emits the selected persisted value', async () => {
    const wrapper = mount(ErrorRequestSettings, { props: { modelValue: 'hide' }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { errorInsights: zh } } })],
      stubs: { NewFeatureBadge: true },
    } })
    const radios = wrapper.findAll('input[type="radio"]')
    expect(radios).toHaveLength(2)
    expect((radios[0].element as HTMLInputElement).checked).toBe(true)
    await radios[1].setValue()
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual(['collapse'])
    await wrapper.setProps({ modelValue: 'collapse' })
    expect((radios[1].element as HTMLInputElement).checked).toBe(true)
    expect(wrapper.text()).toContain('403')
  })
})
