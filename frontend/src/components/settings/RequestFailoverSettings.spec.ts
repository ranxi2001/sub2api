import { mount, flushPromises, enableAutoUnmount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import RequestFailoverSettings from './RequestFailoverSettings.vue'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'

enableAutoUnmount(afterEach)
const api = vi.hoisted(() => ({ getRequestFailoverSettings: vi.fn(), updateRequestFailoverSettings: vi.fn() }))
vi.mock('@/api', () => ({ adminAPI: { settings: api } }))

const defaults = { enabled: false, first_output_seconds: 30, high_effort_first_output_seconds: 120, max_timeout_switches: 2 }

beforeEach(() => {
  vi.resetAllMocks()
  api.getRequestFailoverSettings.mockResolvedValue({ ...defaults })
  api.updateRequestFailoverSettings.mockImplementation(async settings => settings)
})

async function open(locale = 'zh') {
  const wrapper = mount(RequestFailoverSettings, { global: { plugins: [createI18n({ legacy: false, locale, messages: { en, zh } })] } })
  await flushPromises()
  return wrapper
}

const save = async (w: Awaited<ReturnType<typeof open>>) => {
  await w.get('[data-testid="request-failover-save"]').trigger('click')
  await flushPromises()
}

describe('Request failover settings', () => {
  it.each([['zh', '自动换号设置已保存'], ['en', 'Switching settings saved']])('loads and saves in %s', async (locale, message) => {
    const w = await open(locale)
    const toggle = w.get('[data-testid="request-failover-enabled"]')
    expect(toggle.attributes('aria-checked')).toBe('false')
    expect(w.findAll('input')).toHaveLength(0)
    await toggle.trigger('click')
    expect(w.findAll<HTMLInputElement>('input').map(input => input.element.value)).toEqual(['30', '120', '2'])
    expect(w.text()).not.toContain('admin.settings')
    await w.get('#request-failover-first_output_seconds').setValue('45')
    await save(w)
    expect(api.updateRequestFailoverSettings).toHaveBeenCalledWith({ ...defaults, enabled: true, first_output_seconds: 45 })
    expect(w.get('[role="status"]').text()).toContain(message)
  })

  it('hides the limits while switching is off and keeps their values', async () => {
    api.getRequestFailoverSettings.mockResolvedValueOnce({ ...defaults, enabled: true, first_output_seconds: 45 })
    const w = await open()
    await w.get('[data-testid="request-failover-enabled"]').trigger('click')
    expect(w.findAll('input')).toHaveLength(0)
    await save(w)
    expect(api.updateRequestFailoverSettings).toHaveBeenCalledWith({ ...defaults, first_output_seconds: 45 })
  })

  it.each([
    ['first_output_seconds', '', '普通请求'],
    ['first_output_seconds', '4', '5–1800'],
    ['first_output_seconds', '30.5', '整数'],
    ['high_effort_first_output_seconds', '1801', '高推理请求'],
    ['high_effort_first_output_seconds', '20', '不能比普通请求短'],
    ['max_timeout_switches', '6', '0–5'],
  ])('explains why %s=%s cannot be saved', async (field, value, reason) => {
    const w = await open()
    await w.get('[data-testid="request-failover-enabled"]').trigger('click')
    await w.get(`#request-failover-${field}`).setValue(value)
    await save(w)
    expect(api.updateRequestFailoverSettings).not.toHaveBeenCalled()
    expect(w.get('[role="alert"]').text()).toContain(reason)
  })

  it('can be loaded again after a failure', async () => {
    api.getRequestFailoverSettings.mockRejectedValueOnce(new Error('unavailable'))
    const w = await open()
    expect(w.get('[role="alert"]').text()).toBe('加载自动换号设置失败')
    expect(w.find('input').exists()).toBe(false)
    await w.get('button').trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="request-failover-enabled"]').attributes('aria-checked')).toBe('false')
    expect(w.findAll('input')).toHaveLength(0)
  })

  it('keeps edits when saving fails', async () => {
    api.updateRequestFailoverSettings.mockRejectedValue(new Error('write failed'))
    const w = await open()
    await w.get('[data-testid="request-failover-enabled"]').trigger('click')
    await w.get('#request-failover-max_timeout_switches').setValue('0')
    await save(w)
    expect(w.find('[role="alert"]').exists()).toBe(true)
    expect(w.find('[role="status"]').exists()).toBe(false)
    expect(w.get<HTMLInputElement>('#request-failover-max_timeout_switches').element.value).toBe('0')
  })
})
