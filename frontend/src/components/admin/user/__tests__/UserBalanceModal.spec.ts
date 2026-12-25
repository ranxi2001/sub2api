import { createPinia, setActivePinia } from 'pinia'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import UserBalanceModal from '../UserBalanceModal.vue'
import type { AdminUser } from '@/types'
const mocks = vi.hoisted(() => ({ updateBalance: vi.fn(), showError: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { users: mocks } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 9 } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
beforeEach(() => { localStorage.clear(); setActivePinia(createPinia()); vi.clearAllMocks(); vi.spyOn(console, 'error').mockImplementation(() => {}) })
afterEach(() => vi.restoreAllMocks())
describe('balance operation error feedback', () => {
  it('emits the server balance and prevents duplicate submissions while a deposit is pending', async () => {
    const committed = { id: 1, email: 'a@example.com', balance: 5.75 } as AdminUser
    let finish!: (user: AdminUser) => void
    mocks.updateBalance.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const w = mount(UserBalanceModal, { props: { show: true, operation: 'add', user: { ...committed, balance: 5 } },
      global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } } })
    await w.get('input[type="number"]').setValue('1')
    await w.get('form').trigger('submit')
    await w.get('form').trigger('submit')
    expect(mocks.updateBalance).toHaveBeenCalledOnce()
    finish(committed)
    await flushPromises()
    expect(w.emitted('success')).toEqual([[committed]])
    expect(w.emitted('close')).toHaveLength(1)
  })
  it.each([
    [{ message: 'User balance changed; retry' }, 'User balance changed; retry'],
    [{ response: { data: { detail: 'Legacy detail' } } }, 'Legacy detail'],
    [{}, 'common.error'],
  ])('shows the available API error and keeps the dialog open', async (error, message) => {
    mocks.updateBalance.mockRejectedValueOnce(error)
    const w = mount(UserBalanceModal, { props: { show: true, operation: 'add', user: { id: 1, email: 'a@example.com', balance: 5 } as AdminUser },
      global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } } })
    await w.get('input[type="number"]').setValue('1')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(mocks.showError).toHaveBeenCalledWith(message)
    expect(w.emitted('success')).toBeUndefined(); expect(w.emitted('close')).toBeUndefined()
    expect(w.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  })
})

describe('affiliate rebate reversal on refund', () => {
  const user = { id: 1, email: 'a@example.com', balance: 5 } as AdminUser
  const mountModal = (operation: 'add' | 'subtract') => mount(UserBalanceModal, { props: { show: true, operation, user },
    global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } } })
  const checkbox = 'input[name="reverse_affiliate_rebate"]'

  it.each([true, false])('sends the checkbox state with a refund (%s)', async (checked) => {
    mocks.updateBalance.mockResolvedValueOnce(user)
    const w = mountModal('subtract')
    expect((w.get(checkbox).element as HTMLInputElement).checked).toBe(true)
    await w.get(checkbox).setValue(checked)
    await w.get('input[type="number"]').setValue('2')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(mocks.updateBalance).toHaveBeenCalledWith(1, 2, 'subtract', '', checked)
  })

  it('does not offer the option for deposits', async () => {
    mocks.updateBalance.mockResolvedValueOnce(user)
    const w = mountModal('add')
    expect(w.find(checkbox).exists()).toBe(false)
    await w.get('input[type="number"]').setValue('2')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(mocks.updateBalance).toHaveBeenCalledWith(1, 2, 'add', '')
  })

  it('keeps the new feature badge dismissed after reopening', async () => {
    const w = mountModal('subtract')
    await w.get('[data-testid="new-feature-badge"]').trigger('click')
    expect(w.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    w.unmount()
    setActivePinia(createPinia())
    expect(mountModal('subtract').find('[data-testid="new-feature-badge"]').exists()).toBe(false)
  })
})
