import { createPinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AccountAntiDistillationSettings from '../AccountAntiDistillationSettings.vue'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  save: vi.fn(),
  showSuccess: vi.fn(),
}))

vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { getAntiDistillation: mocks.get, saveAntiDistillation: mocks.save } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: mocks.showSuccess }) }))
vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

describe('AccountAntiDistillationSettings', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue({ enabled: false, pause_minutes: 5 })
    mocks.save.mockReset().mockImplementation(async (_id, config) => config)
    mocks.showSuccess.mockReset()
  })

  it('loads, validates and saves settings with read-back values', async () => {
    const wrapper = mount(AccountAntiDistillationSettings, {
      props: { accountId: 41, userId: 7 },
      global: { plugins: [createPinia()] },
    })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(41)
    await wrapper.get('[data-testid="anti-distillation-toggle"]').trigger('click')
    await wrapper.get('[data-testid="anti-distillation-minutes"]').setValue('12')
    mocks.save.mockResolvedValueOnce({ enabled: true, pause_minutes: 17 })
    await wrapper.get('[data-testid="anti-distillation-save"]').trigger('click')
    await flushPromises()
    expect(mocks.save).toHaveBeenCalledWith(41, { enabled: true, pause_minutes: 12 })
    expect(wrapper.get<HTMLInputElement>('[data-testid="anti-distillation-minutes"]').element.value).toBe('17')
    expect(mocks.showSuccess).toHaveBeenCalled()
    wrapper.unmount()
  })

  it('rejects invalid duration and reloads when account changes', async () => {
    const wrapper = mount(AccountAntiDistillationSettings, {
      props: { accountId: 41 },
      global: { plugins: [createPinia()] },
    })
    await flushPromises()
    await wrapper.get('[data-testid="anti-distillation-toggle"]').trigger('click')
    await wrapper.get('[data-testid="anti-distillation-minutes"]').setValue('0')
    expect(wrapper.get<HTMLButtonElement>('[data-testid="anti-distillation-save"]').element.disabled).toBe(true)
    await wrapper.setProps({ accountId: 42 })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(42)
    wrapper.unmount()
  })
})
