import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import UpstreamRoutesEditor from '../UpstreamRoutesEditor.vue'
import { emptyUpstreamRoute, type UpstreamRouteRow } from '@/utils/upstreamRoutes'

vi.mock('vue-i18n', async () => ({
  ...(await vi.importActual<typeof import('vue-i18n')>('vue-i18n')),
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => (params ? `${key} ${JSON.stringify(params)}` : key) })
}))

function mountEditor(rows: UpstreamRouteRow[] = []) {
  const state = reactive({ rows })
  const wrapper = mount(UpstreamRoutesEditor, {
    props: {
      modelValue: state.rows,
      'onUpdate:modelValue': async (next: UpstreamRouteRow[]) => {
        state.rows = next
        await wrapper.setProps({ modelValue: state.rows })
      }
    },
    global: { stubs: { Icon: true, NewFeatureBadge: true } }
  })
  return { wrapper, state }
}

describe('UpstreamRoutesEditor', () => {
  it('fills, appends and replaces rules from templates', async () => {
    const { wrapper, state } = mountEditor()
    expect(wrapper.find('[data-testid="upstream-routes-append"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="upstream-routes-result"]').exists()).toBe(false)

    await wrapper.get('[data-testid="upstream-routes-template"]').setValue('claudeAndChat')
    await wrapper.get('[data-testid="upstream-routes-replace"]').trigger('click')
    await nextTick()
    expect(state.rows.map(row => row.to)).toEqual(['same', 'chat_completions'])

    await wrapper.get('[data-testid="upstream-routes-template"]').setValue('imagesGemini')
    await wrapper.get('[data-testid="upstream-routes-append"]').trigger('click')
    await nextTick()
    expect(state.rows.map(row => row.to)).toEqual(['same', 'chat_completions', 'gemini'])

    await wrapper.get('[data-testid="upstream-routes-template"]').setValue('allNative')
    await wrapper.get('[data-testid="upstream-routes-replace"]').trigger('click')
    await nextTick()
    expect(state.rows).toEqual([emptyUpstreamRoute({ to: 'same' })])
  })

  it('edits formats, order and rows', async () => {
    const { wrapper, state } = mountEditor([emptyUpstreamRoute({ to: 'responses' }), emptyUpstreamRoute({ to: 'anthropic' })])
    const chip = wrapper.get('[data-testid="upstream-route-0-from-gemini"]')
    await chip.trigger('click')
    expect(state.rows[0].from).toEqual(['gemini'])
    expect(chip.attributes('aria-pressed')).toBe('true')
    await chip.trigger('click')
    expect(state.rows[0].from).toEqual([])

    await wrapper.get('[data-testid="upstream-route-0"] button[title$="moveDown"]').trigger('click')
    expect(state.rows.map(row => row.to)).toEqual(['anthropic', 'responses'])
    await wrapper.get('[data-testid="upstream-route-0"] button[title$="remove"]').trigger('click')
    expect(state.rows.map(row => row.to)).toEqual(['responses'])
    await wrapper.get('[data-testid="upstream-routes-add"]').trigger('click')
    expect(state.rows).toHaveLength(2)
  })

  it('explains the result and marks a rule that cannot work', async () => {
    const { wrapper } = mountEditor([emptyUpstreamRoute({ from: ['anthropic'], to: 'openai_images' })])
    expect(wrapper.get('[role="alert"]').text()).toContain('problems.conversion')
    await wrapper.get('[data-testid="upstream-route-0-to"]').setValue('responses')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="upstream-routes-result"]').text()).toContain('resultConvert {"format":"Responses"}')
  })

  it('warns about a rule that never applies until it moves up', async () => {
    const { wrapper } = mountEditor([emptyUpstreamRoute({ to: 'chat_completions' }), emptyUpstreamRoute({ from: ['responses'], models: 'gpt-5*', to: 'same' })])
    expect(wrapper.get('[data-testid="upstream-route-1-shadowed"]').text()).toContain('Responses')
    await wrapper.get('[data-testid="upstream-route-1"] button[title$="moveUp"]').trigger('click')
    expect(wrapper.find('[data-testid$="-shadowed"]').exists()).toBe(false)
  })

  it('shows where one model goes', async () => {
    const { wrapper } = mountEditor([emptyUpstreamRoute({ models: '*image*', to: 'gemini' })])
    const result = wrapper.get('[data-testid="upstream-routes-result"]')
    expect(result.text()).toContain('previewHint')
    expect(result.text()).not.toContain('resultConvert')
    await wrapper.get('[data-testid="upstream-routes-preview-model"]').setValue('gemini-3-pro-image')
    expect(result.text()).not.toContain('previewHint')
    expect(result.text()).toContain('resultConvert {"format":"Gemini"}')
    expect(result.text()).toContain('rule {"n":1}')
  })
})
