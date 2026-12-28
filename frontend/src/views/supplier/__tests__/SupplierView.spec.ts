import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SupplierView from '../SupplierView.vue'
import { supplierAccounts, supplyTerms } from '@/api/supplierAccounts'
import type { Account } from '@/types'
vi.mock('@/views/admin/AccountsView.vue', () => ({ default: { name: 'AccountsView', props: { supplier: Boolean, initialSearch: String }, template: '<section />' } }))
vi.mock('@/views/user/ProfileView.vue', () => ({ default: { template: '<section />' } }))

const { get, post, patch } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), patch: vi.fn() }))
const remove = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ default: { get, post, patch, delete: remove } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const { logout, push } = vi.hoisted(() => ({ logout: vi.fn(), push: vi.fn() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ logout }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))

describe('SupplierView', () => {
  beforeEach(() => {
    get.mockReset()
    post.mockReset()
    patch.mockReset()
    remove.mockReset()
    logout.mockReset()
    push.mockReset()
    get.mockImplementation((path: string) => Promise.resolve({ data: path.endsWith('/overview') ? { profile: { name: 'Supplier A', today: {}, counts: {} }, items: [] } : { items: [] } }))
  })

  it('publishes the catalog and accepts only the displayed versions', async () => {
    const offer = { id: 8, rate_version: 3, name: 'Edge', applicable_rate: 0.07, supplier_rate_previous: 0.04, pricing_status: 'awaiting_acceptance', rate_source: 'account_custom' }
    get.mockImplementation(async (path: string) => ({ data: { items: path.endsWith('/prices') ? [offer] : path.endsWith('/rate-products') ? [{ id: 1, name: 'Pro200', rate: 0.05 }] : [] } }))
    const wrapper = mount(SupplierView)
    await flushPromises()
    expect(wrapper.findAll('nav button')).toHaveLength(3)
    expect(wrapper.text()).toContain('Pro200')
    expect(wrapper.text()).toContain('0.04 → 0.07')
    await wrapper.findAll('button').find(button => button.text() === 'supplierPortal.acceptRate')!.trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/supplier/accounts/8/accept-rate', { rate_version: 3 })
    await wrapper.findAll('button').find(button => button.text().startsWith('supplierPortal.acceptAllRates'))!.trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/supplier/accounts/accept-rates', { offers: [{ id: 8, rate_version: 3 }] })
    wrapper.unmount()
  })

  it('logs out from the header and returns to the login page', async () => {
    logout.mockResolvedValue(undefined)
    push.mockResolvedValue(undefined)
    const wrapper = mount(SupplierView)
    await flushPromises()
    const logoutButton = wrapper.findAll('button').find((b) => b.text() === 'nav.logout')
    expect(logoutButton).toBeDefined()
    await logoutButton!.trigger('click')
    await flushPromises()
    expect(logout).toHaveBeenCalledTimes(1)
    expect(push).toHaveBeenCalledWith('/login')
  })

  it('mounts account management in supplier mode', async () => {
    const wrapper = mount(SupplierView)
    await flushPromises()
    await wrapper.findAll('nav button')[1].trigger('click')
    expect(wrapper.getComponent({ name: 'AccountsView' }).props('supplier')).toBe(true)
    wrapper.unmount()
  })

  it('sends supply terms and omits management fields on full create and edit', async () => {
    post.mockResolvedValue({ data: { id: 8 } })
    patch.mockResolvedValue({ data: { id: 8 } })
    const terms = supplyTerms({ declared_rate: 0, supply_forbid_distillation: true })
    const fields = { name: 'Edge', credentials: { api_key: 'key' }, group_ids: [4], rate_multiplier: 5, provider_id: 2 }
    const account = { id: 8, platform: 'openai', type: 'apikey' } as Account
    await supplierAccounts.create({ ...fields, platform: account.platform, type: account.type }, terms)
    await supplierAccounts.update(account, fields, terms)
    const expected = { ...terms, name: 'Edge', credentials: fields.credentials, platform: 'openai', type: 'apikey' }
    expect(post).toHaveBeenCalledWith('/supplier/accounts/full', expected)
    expect(patch).toHaveBeenCalledWith('/supplier/accounts/8', expected)
  })
})
