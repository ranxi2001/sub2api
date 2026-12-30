import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import Matrix from '../TaskPriceMatrix.vue'
import en from '@/i18n/locales/en/taskPriceMatrix'

const fields = [
  { key: 'mode', type: 'enum' as const, values: ['a', 'b'] },
  { key: 'seconds', type: 'number' as const, unit: 'second' as const },
]
function open() {
  return mount(Matrix, { props: { fields, expression: 'original', currency: 'CNY' }, global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { taskPriceMatrix: en } } })] } })
}
describe('price matrix interaction', () => {
  it('requires preview and confirmation and can undo replacement', async () => {
    const wrapper = open()
    expect(wrapper.text()).toContain('CNY')
    await wrapper.get('[data-testid="matrix-preview"]').trigger('click')
    expect(wrapper.find('[data-testid="matrix-apply"]').exists()).toBe(false)
    const inputs = wrapper.findAll('input')
    for (const input of inputs) await input.setValue('1')
    await wrapper.get('[data-testid="matrix-preview"]').trigger('click')
    expect(wrapper.emitted('replace')).toBeUndefined()
    const generated = wrapper.get('[data-testid="matrix-expression"]').text()
    await wrapper.get('[data-testid="matrix-apply"]').trigger('click')
    expect(wrapper.emitted('replace')?.[0]).toEqual([generated])
    await wrapper.setProps({ expression: generated })
    await wrapper.get('[data-testid="matrix-undo"]').trigger('click')
    expect(wrapper.emitted('replace')?.[1]).toEqual(['original'])
  })
  it('restores row inputs when dimensions disappear and return', async () => {
    const wrapper = open()
    await wrapper.findAll('input')[0].setValue('7')
    await wrapper.findAll('input')[1].setValue('2')
    await wrapper.setProps({ fields: [fields[1]] })
    await wrapper.setProps({ fields })
    expect((wrapper.findAll('input')[0].element as HTMLInputElement).value).toBe('7')
    expect((wrapper.findAll('input')[1].element as HTMLInputElement).value).toBe('2')
  })
})
