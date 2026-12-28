import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SupplierView from '../SupplierView.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

const { get, post, put } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
const remove = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ default: { get, post, put, delete: remove } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const { logout, push } = vi.hoisted(() => ({ logout: vi.fn(), push: vi.fn() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ logout }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))

describe('SupplierView', () => {
  beforeEach(() => {
    get.mockReset()
    post.mockReset()
    put.mockReset()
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

  it('shows the pending account price and keeps scheduling unavailable until acceptance', async () => {
    const wrapper = mount(SupplierView)
    await flushPromises()
    get.mockResolvedValueOnce({ data: { items: [{
      id: 8, name: 'Edge', review_status: 'approved', supplier_rate_accepted: false,
      pricing_status: 'awaiting_acceptance', applicable_rate: 0.05, rate_version: 4, rate_source: 'standard_product'
    }] } })
    await wrapper.findAll('nav button')[1].trigger('click')
    await flushPromises()
    const card = wrapper.get('article')
    expect(card.text()).toContain('supplierPortal.pendingHint')
    expect(card.text()).toContain('supplierPortal.awaiting_acceptance')
    expect(card.text()).toContain('supplierPortal.rateSources.standard_product')
    expect(card.text()).not.toContain('supplierPortal.start')
    await card.findAll('button').find(button => button.text() === 'supplierPortal.acceptRate')!.trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/supplier/accounts/8/accept-rate', { rate_version: 4 })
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

  it('renders supplier accounts and the write-only import form', async () => {
    const wrapper = mount(SupplierView)
    await flushPromises()
    await wrapper.findAll('button')[1].trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('supplierPortal.import')
    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
    await wrapper.get('form input').setValue('Edge')
    const input = wrapper.get('input[type=password]')
    await input.trigger('paste', { clipboardData: { getData: () => 'key-a\r\nkey-b\n' } })
    expect(wrapper.findAll('input[type=password]')).toHaveLength(2)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/supplier/accounts', { items: [
      expect.objectContaining({ name: 'Edge-1', credentials: { api_key: 'key-a', base_url: '' } }),
      expect.objectContaining({ name: 'Edge-2', credentials: { api_key: 'key-b', base_url: '' } })
    ] })
    expect((wrapper.get('input[type=password]').element as HTMLInputElement).value).toBe('')
  })

  it('only deletes a supplier account after confirmation', async () => {
    const wrapper = mount(SupplierView, { global: { stubs: { ConfirmDialog: true } } })
    await flushPromises()
    get.mockResolvedValueOnce({ data: { items: [{ id: 8, name: 'Edge', review_status: 'pending' }] } })
    await wrapper.findAll('button')[1].trigger('click')
    await flushPromises()
    await wrapper.get('article button').trigger('click')
    const dialog = wrapper.getComponent(ConfirmDialog)
    expect(dialog.props('show')).toBe(true)
    expect(remove).not.toHaveBeenCalled()
    dialog.vm.$emit('confirm')
    await flushPromises()
    expect(remove).toHaveBeenCalledWith('/supplier/accounts/8')
  })
})
