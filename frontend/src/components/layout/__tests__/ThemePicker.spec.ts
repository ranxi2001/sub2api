import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it } from 'vitest'
import ThemePicker from '../ThemePicker.vue'
import { applySiteTheme, DEFAULT_SITE_THEME, setThemePreset } from '@/composables/useSiteTheme'

describe('ThemePicker', () => {
  beforeEach(() => {
    localStorage.clear()
    setThemePreset(null)
    applySiteTheme(DEFAULT_SITE_THEME, { colorMode: true })
  })
  it('opens by keyboard, saves selections, restores defaults and returns Escape focus', async () => {
    const wrapper = mount(ThemePicker, { attachTo: document.body, global: { plugins: [createI18n({ legacy: false, locale: 'zh' })] } })
    const trigger = wrapper.get('button')
    await trigger.trigger('click')
    await wrapper.get('input[value="orange"]').setValue(true)
    expect(localStorage.getItem('site-theme-preset')).toBe('orange')
    const modes = wrapper.findAll('input[name="customer-mode"]')
    await modes[2].setValue(true)
    expect(localStorage.getItem('theme')).toBe('dark')
    await modes[0].setValue(true)
    expect(localStorage.getItem('theme')).toBeNull()
    await wrapper.get('input[name="customer-preset"]').setValue(true)
    expect(localStorage.getItem('site-theme-preset')).toBeNull()
    await wrapper.trigger('keydown', { key: 'Escape' })
    expect(trigger.attributes('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(trigger.element)
    wrapper.unmount()
  })
})
