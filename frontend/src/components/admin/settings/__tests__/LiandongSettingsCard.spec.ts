import { describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { reactive } from 'vue'
import ProxySelector from '@/components/common/ProxySelector.vue'
import LiandongSettingsCard from '../LiandongSettingsCard.vue'
import { createLiandongForm, liandongPayload } from '../liandongForm'

const settings = vi.hoisted(() => ({ probeLiandong: vi.fn(), syncLiandongPricing: vi.fn() }))
vi.mock('@/api', () => ({ adminAPI: { settings } }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key }),
}))

function setupCard() {
  const form = reactive(createLiandongForm({ liandong_merchant_token_configured: true }))
  const wrapper = shallowMount(LiandongSettingsCard, { props: { modelValue: form, proxies: [] } })
  return { wrapper, form }
}

describe('LiandongSettingsCard', () => {
  it('sends both proxy settings, then clears the managed selection for manual sync', async () => {
    const { wrapper } = setupCard()
    settings.probeLiandong.mockResolvedValue({ ok: true, proxy_mode: 'pool', proxy_summary: 'Proxy #12' })
    settings.syncLiandongPricing.mockResolvedValue({ updated: 2 })
    const proxy = wrapper.getComponent(ProxySelector)
    proxy.vm.$emit('update:modelValue', 12)
    await wrapper.get('[data-testid="ld-proxy"]').setValue('socks5h://localhost:1080')
    await wrapper.get('#liandong_merchant_token').setValue('new-token')
    await wrapper.get('[data-testid="ld-probe"]').trigger('click')
    await flushPromises()
    expect(settings.probeLiandong).toHaveBeenCalledWith(expect.objectContaining({
      proxy_id: 12, proxy_url: 'socks5h://localhost:1080', merchant_token: 'new-token',
    }))
    expect(wrapper.text()).toContain('Proxy #12')
    proxy.vm.$emit('update:modelValue', null)
    await wrapper.vm.$nextTick()
    await wrapper.get('[data-testid="ld-sync"]').trigger('click')
    await flushPromises()
    expect(settings.syncLiandongPricing).toHaveBeenCalledWith(expect.objectContaining({
      proxy_id: 0, proxy_url: 'socks5h://localhost:1080',
    }))
  })

  it('imports suggested faces once and keeps manual edits', async () => {
    const { wrapper, form } = setupCard()
    settings.probeLiandong.mockResolvedValue({
      ok: false, shop_products: [{ goods_key: 'g', name: 'Card', suggested_face: 20 }],
    })
    await wrapper.get('[data-testid="ld-probe"]').trigger('click')
    await flushPromises()
    const button = wrapper.get('[data-testid="ld-import"]')
    await button.trigger('click')
    expect(form.liandong_goods_map).toEqual([{ goods_key: 'g', face: 20 }])
    await wrapper.get('input[type="number"]').setValue(50)
    await button.trigger('click')
    expect(form.liandong_goods_map).toEqual([{ goods_key: 'g', face: 50 }])
  })

  it('does not echo configured flags or saved secrets in an update', () => {
    const form = createLiandongForm({ liandong_merchant_cookie_configured: true })
    form.liandong_clear_merchant_token = true
    const payload = liandongPayload(form)
    expect(payload).not.toHaveProperty('liandong_merchant_cookie_configured')
    expect(payload.liandong_merchant_cookie).toBeUndefined()
    expect(createLiandongForm(payload).liandong_clear_merchant_token).toBe(false)
  })
})
