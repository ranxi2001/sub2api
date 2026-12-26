import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SuppliersView from '../SuppliersView.vue'

const { get, post, put } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ default: { get, post, put } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))

describe('SuppliersView', () => {
  beforeEach(() => {
    get.mockReset()
    post.mockReset()
    put.mockReset()
    get.mockResolvedValue({ data: { items: [{ id: 1, name: 'Supplier A', status: 'active' }] } })
  })

  it('shows the supplier list and review queue tab', async () => {
    const wrapper = mount(SuppliersView)
    await flushPromises()
    expect(wrapper.text()).toContain('Supplier A')
    expect(wrapper.text()).toContain('supplierPortal.review')
  })
})
