import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import GroupAPIFormatsField from '../GroupAPIFormatsField.vue'

vi.mock('vue-i18n', async () => ({
  ...(await vi.importActual<typeof import('vue-i18n')>('vue-i18n')),
  useI18n: () => ({ t: (key: string) => key })
}))

describe('GroupAPIFormatsField', () => {
  it('stores every format as an empty list and keeps at least one', async () => {
    let value: string[] = []
    const wrapper = mount(GroupAPIFormatsField, {
      props: { modelValue: value, 'onUpdate:modelValue': (next: string[]) => { value = next; void wrapper.setProps({ modelValue: next }) } },
      global: { stubs: { NewFeatureBadge: true } }
    })
    const box = (format: string) => wrapper.get<HTMLInputElement>(`[data-testid="group-api-format-${format}"]`)
    expect(box('gemini').element.checked).toBe(true)
    await box('gemini').trigger('change')
    expect(value).toEqual(['chat_completions', 'responses', 'anthropic', 'openai_images'])
    await box('gemini').trigger('change')
    expect(value).toEqual([])
    for (const format of ['responses', 'anthropic', 'gemini', 'openai_images']) await box(format).trigger('change')
    expect(value).toEqual(['chat_completions'])
    expect(box('chat_completions').element.disabled).toBe(true)
  })
})
