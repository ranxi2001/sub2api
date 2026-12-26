import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SupplierView from '../SupplierView.vue'

const { get, post, put } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ default: { get, post, put } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('SupplierView', () => {
  beforeEach(() => {
    get.mockReset()
    post.mockReset()
    put.mockReset()
    get.mockImplementation((path: string) => Promise.resolve({ data: path.endsWith('/overview') ? { profile: { name: 'Supplier A', today: {}, counts: {} }, items: [] } : { items: [] } }))
  })

  it('renders supplier accounts and the write-only import form', async () => {
    const wrapper = mount(SupplierView)
    await flushPromises()
    await wrapper.findAll('button')[1].trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('supplierPortal.import')
    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
  })
})
