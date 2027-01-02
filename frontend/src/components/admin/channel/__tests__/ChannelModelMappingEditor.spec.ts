import { afterEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en'
import ChannelModelMappingEditor from '../ChannelModelMappingEditor.vue'

enableAutoUnmount(afterEach)

function mountEditor(modelValue: Record<string, string> = {}) {
  return mount(ChannelModelMappingEditor, {
    props: { modelValue },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
    },
  })
}

describe('ChannelModelMappingEditor', () => {
  it('adds and edits a visual mapping row', async () => {
    const wrapper = mountEditor()
    await wrapper.get('[data-testid="mapping-add-row"]').trigger('click')
    await wrapper.setProps({ modelValue: { 'model-1': '' } })
    const source = wrapper.findAll('input[aria-label="Source model"]')[0]
    await source.setValue('gpt-alias')
    await source.trigger('change')
    await wrapper.setProps({ modelValue: { 'gpt-alias': '' } })
    await wrapper.findAll('input[aria-label="Target model"]')[0].setValue('gpt-4o')
    expect(wrapper.emitted('update:modelValue')?.at(-1)?.[0]).toEqual({ 'gpt-alias': 'gpt-4o' })
  })

  it('imports batch mappings and rejects duplicates', async () => {
    const wrapper = mountEditor()
    await wrapper.get('[data-testid="mapping-batch-input"]').setValue('gpt-4o -> gpt-4o-mini\nclaude-3 => claude-3-5-sonnet')
    await wrapper.get('[data-testid="mapping-batch-apply"]').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')?.at(-1)?.[0]).toEqual({ 'gpt-4o': 'gpt-4o-mini', 'claude-3': 'claude-3-5-sonnet' })

    await wrapper.setProps({ modelValue: { 'gpt-4o': 'gpt-4o-mini', 'claude-3': 'claude-3-5-sonnet' } })
    await wrapper.get('[data-testid="mapping-batch-input"]').setValue('gpt-4o -> another')
    await wrapper.get('[data-testid="mapping-batch-apply"]').trigger('click')
    expect(wrapper.get('[role="alert"]').text()).toContain('gpt-4o')
  })

  it('validates JSON mode before applying it', async () => {
    const wrapper = mountEditor({ alias: 'target' })
    await wrapper.get('[data-testid="mapping-json-mode"]').trigger('click')
    const input = wrapper.get('[data-testid="mapping-json-input"]')
    await input.setValue('{"alias": 1}')
    await wrapper.get('[data-testid="mapping-json-apply"]').trigger('click')
    expect(wrapper.get('[role="alert"]').text()).toContain('valid JSON')

    await input.setValue('{"alias":"new-target","second":"target-2"}')
    await wrapper.get('[data-testid="mapping-json-apply"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')?.at(-1)?.[0]).toEqual({ alias: 'new-target', second: 'target-2' })
    expect(wrapper.get('[data-testid="mapping-visual-mode"]').attributes('aria-selected')).toBe('true')
  })
})
