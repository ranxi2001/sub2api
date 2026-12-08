import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { Group } from '@/types'
import KeyAdditionalGroups from '../KeyAdditionalGroups.vue'

vi.mock('vue-i18n', async (original) => ({
  ...await original<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))

const groups = [
  { id: 1, name: 'Primary', platform: 'openai', rate_multiplier: 1 },
  { id: 2, name: 'Claude', platform: 'anthropic', rate_multiplier: 0.2 },
  { id: 3, name: 'GPT', platform: 'openai', rate_multiplier: 0.1 },
  { id: 4, name: 'Personal free', platform: 'openai', rate_multiplier: 3 },
  { id: 5, name: 'Equal rate', platform: 'openai', rate_multiplier: 0.1 },
] as Group[]
const setup = (overrides = {}) => mount(KeyAdditionalGroups, {
  props: { groups, modelValue: [2], primaryGroupId: 1, userRates: { 4: 0 }, ...overrides },
  global: { stubs: { GroupBadge: true } },
})
const ids = (wrapper: ReturnType<typeof setup>) => wrapper.findAll('input[type="checkbox"]').map(input => Number(input.attributes('value')))

describe('Additional key groups', () => {
  it('sorts numerically by personal rate, keeps equal-rate order and restores the original order', async () => {
    const wrapper = setup()
    expect(ids(wrapper)).toEqual([2, 3, 4, 5])
    await wrapper.get('[data-testid="group-rate-sort"]').setValue('asc')
    expect(ids(wrapper)).toEqual([4, 3, 5, 2])
    await wrapper.get('[data-testid="group-rate-sort"]').setValue('desc')
    expect(ids(wrapper)).toEqual([2, 3, 5, 4])
    await wrapper.get('[data-testid="group-rate-sort"]').setValue('default')
    expect(ids(wrapper)).toEqual([2, 3, 4, 5])
    expect(groups.map(group => group.id)).toEqual([1, 2, 3, 4, 5])
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('retains hidden selections when choosing another platform and recovers a removed filter', async () => {
    const wrapper = setup()
    await wrapper.get('[data-testid="group-platform-filter"]').setValue('openai')
    expect(ids(wrapper)).toEqual([3, 4, 5])
    await wrapper.get('input[value="3"]').setValue(true)
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([[2, 3]])
    await wrapper.setProps({ modelValue: [2, 3] })
    await wrapper.get('[data-testid="group-platform-filter"]').setValue('anthropic')
    expect(wrapper.get<HTMLInputElement>('input[value="2"]').element.checked).toBe(true)
    await wrapper.setProps({ primaryGroupId: 2 })
    expect(ids(wrapper)).toEqual([1, 3, 4, 5])
    expect(wrapper.get<HTMLSelectElement>('select').element.value).toBe('')
  })

  it('counts the primary and hidden selections toward the limit while allowing deselection', async () => {
    const wrapper = setup({ modelValue: [1, 2, 3], maxGroups: 3 })
    await wrapper.get('[data-testid="group-platform-filter"]').setValue('openai')
    expect(wrapper.get<HTMLInputElement>('input[value="4"]').element.disabled).toBe(true)
    expect(wrapper.get<HTMLInputElement>('input[value="3"]').element.disabled).toBe(false)
    await wrapper.get('input[value="3"]').setValue(false)
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([[1, 2]])
    await wrapper.setProps({ modelValue: [1, 2] })
    expect(wrapper.get<HTMLInputElement>('input[value="4"]').element.disabled).toBe(false)
  })
})
