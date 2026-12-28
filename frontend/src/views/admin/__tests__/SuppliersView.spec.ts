import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import SuppliersView from '../SuppliersView.vue'
import SupplierBoardView from '../SupplierBoardView.vue'
import SupplierSettingsView from '../SupplierSettingsView.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

const { get, post, put, copy, success } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), copy: vi.fn(), success: vi.fn() }))
vi.mock('@/api/client', () => ({ default: { get, post, put }, apiClient: { get } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: success }) }))
vi.mock('@/stores', () => ({ useAuthStore: () => ({ isSimpleMode: false }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: {id: 1} }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: copy }) }))
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: { props: ['show'], template: '<div v-if="show" role="dialog"><slot /><slot name="footer" /></div>' } }))
vi.mock('@/components/common/GroupBadge.vue', () => ({ default: { props: ['name'], template: '<span>{{ name }}</span>' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))

const account = { account_id: 9, supplier_id: 1, account_name: 'Edge', supplier_name: 'Supplier A', platform: 'openai', status: 'active', schedulable: true, effective_rate: 0 }

describe('supplier administration', () => {
  beforeEach(() => {
    get.mockReset()
    post.mockReset()
    put.mockReset()
    const responses: Record<string, unknown> = {
      '/admin/supplier-rate-products': { items: [{ id: 7, name: 'Pro200', enabled: true, rate: 0.05 }] },
      '/admin/suppliers': { items: [{ id: 1, name: 'Supplier A', status: 'active', source: 'grant', default_settlement_rate: 1.5 }] },
      '/admin/supplier-invite': { register_path: '/register?supplier_invite=first' },
      '/admin/supplier-accounts/pending': { items: [{ id: 5, name: 'Pending', supplier_id: 1, supplier_name: 'Supplier A', platform: 'openai', declared_rate: 1 }] },
      '/admin/supplier-groups': { items: [{ id: 3, name: 'Standard', supply_distillation: false, supply_coding_annotation: true }] },
      '/admin/groups/all': [{ id: 3, name: 'Standard', platform: 'openai' }, { id: 4, name: 'Premium', platform: 'openai' }],
      '/admin/supplier-settings': { rules: [], overrides: { '2': [3] } },
      '/admin/supplier-board': {
        groups: [3, 4].map(group_id => ({ group_id, group_name: `Pool ${group_id}`, accounts: [account] })),
        unbound: [{ ...account, account_id: 10, schedulable: false, reason: '3: supplier_binding_forbidden; 4: future' }]
      }
    }
    get.mockImplementation(async (path: string) => ({ data: responses[path] }))
    post.mockResolvedValue({ data: { id: 2, register_path: '/register?supplier_invite=second' } })
  })

  it('shows the supplier list and review queue tab', async () => {
    const wrapper = mount(SuppliersView)
    await flushPromises()
    expect(wrapper.text()).toContain('Supplier A')
    expect(wrapper.text()).toContain('supplierPortal.review')
    expect(wrapper.text()).toContain('supplierPortal.sources.grant')
    expect(wrapper.findAll('dd').map(cell => cell.text())).toEqual(['1', '1', '1', '0'])
    expect(wrapper.findAll('td')[4].text()).toBe('3')
    expect(wrapper.find('form').exists()).toBe(false)
    await wrapper.findAll('nav button')[1].trigger('click')
    expect(wrapper.text()).toContain('Pending')
    await wrapper.get('input[type=number]').setValue('0')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/admin/supplier-accounts/5/review', { action: 'approve', rate: 0 })
    await wrapper.findAll('nav button')[2].trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Standard')
    await wrapper.findAll('[role=switch]')[0].trigger('click')
    expect(put).toHaveBeenCalledWith('/admin/supplier-groups/3', { supply_distillation: true, supply_coding_annotation: true })
  })

  it('keeps a zero default when creating in a dialog and requires a note to reject', async () => {
    const wrapper = mount(SuppliersView)
    await flushPromises()
    await wrapper.get('header button').trigger('click')
    await wrapper.get('form input').setValue('Supplier B')
    await wrapper.get('input[type=number]').setValue('0')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/admin/suppliers', expect.objectContaining({ name: 'Supplier B', default_settlement_rate: 0 }))
    await wrapper.findAll('nav button')[1].trigger('click')
    await wrapper.get('td button[type=button]').trigger('click')
    expect(wrapper.get('[role=dialog] form button').attributes('disabled')).toBeDefined()
    await wrapper.get('textarea').setValue('Invalid credentials')
    await wrapper.get('[role=dialog] form').trigger('submit')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/admin/supplier-accounts/5/review', { action: 'reject', note: 'Invalid credentials' })
  })

  it('clears a rate explicitly and sends only status when disabling', async () => {
    const wrapper = mount(SuppliersView)
    await flushPromises()
    await wrapper.findAll('td button')[0].trigger('click')
    await wrapper.get('input[type=number]').setValue('')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(put).toHaveBeenCalledWith('/admin/suppliers/1', expect.objectContaining({ default_settlement_rate: null }))
    await wrapper.findAll('td button')[1].trigger('click')
    expect(put).toHaveBeenCalledWith('/admin/suppliers/1', { status: 'disabled' })
  })

  it('copies the site link and only regenerates after confirmation', async () => {
    const wrapper = mount(SuppliersView)
    await flushPromises()
    const invite = wrapper.get('#supplier-invite')
    const buttons = wrapper.findAll('section:first-of-type button')
    await buttons[0].trigger('click')
    expect(copy).toHaveBeenCalledWith(`${location.origin}/register?supplier_invite=first`)
    await buttons[1].trigger('click')
    expect(post).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('supplierPortal.resetWarning')
    wrapper.getComponent(ConfirmDialog).vm.$emit('confirm')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/admin/supplier-invite/regenerate')
    expect((invite.element as HTMLInputElement).value).toBe(`${location.origin}/register?supplier_invite=second`)
  })

  it('allows product assignment but not acceptance on the admin board', async () => {
    const wrapper = mount(SupplierBoardView)
    await flushPromises()
    for (const text of ['Pool 3', 'Pool 4', 'Edge', 'Supplier A', 'supplierPortal.supplying', 'supplierPortal.unbound', '3: supplierPortal.reasons.supplier_binding_forbidden; 4: future']) {
      expect(wrapper.text()).toContain(text)
    }
    expect(wrapper.text()).not.toContain('supplierPortal.acceptRate')
    await wrapper.get('select').setValue('7')
    expect(put).toHaveBeenCalledWith('/admin/supplier-accounts/9/product', { product_id: 7 })
    expect(wrapper.findAll('td')[4].text()).toBe('0')
  })

  it('edits rules, preserves other suppliers and clears an override on save', async () => {
    const wrapper = mount(SupplierSettingsView, { global: { plugins: [createPinia()] } })
    await flushPromises()
    await wrapper.get('form header button').trigger('click')
    await wrapper.get('input[list]').setValue('openai')
    await wrapper.get('input[placeholder]').setValue('gpt-')
    await wrapper.findAll('input[type=checkbox]')[0].setValue(true)
    await wrapper.get('select').setValue('1')
    await wrapper.findAll('input[type=checkbox]')[3].setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    const rules = [{ platform: 'openai', model_pattern: 'gpt-', group_ids: [3] }]
    expect(put).toHaveBeenCalledWith('/admin/supplier-settings', { rules, overrides: { '1': [4], '2': [3] } })
    expect(success).toHaveBeenCalledWith('supplierPortal.reevaluated')
    await wrapper.get('form section:last-of-type .btn-secondary').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(put).toHaveBeenLastCalledWith('/admin/supplier-settings', { rules, overrides: { '2': [3] } })
  })
})
