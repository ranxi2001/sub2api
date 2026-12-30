import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it, vi } from 'vitest'
import type { PriceRow } from '@/api/admin/priceCatalog'
import en from '@/i18n/locales/en/priceCatalog'
import BillingSettlementPanel from '../BillingSettlementPanel.vue'
import PriceCatalogModels from '../PriceCatalogModels.vue'
import { runPriceBatch } from '../catalogWorkspace'

const settlementAPI = vi.hoisted(() => ({ get: vi.fn(), update: vi.fn() }))
vi.mock('@/api/admin/settlementSettings', () => ({ settlementSettingsAPI: settlementAPI }))

function testGlobals() {
  return {
    plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { priceCatalog: en } } })],
    stubs: {
      BaseDialog: { props: ['show'], template: '<section v-if="show" role="dialog"><slot /><slot name="footer" /></section>' },
      NewFeatureBadge: true,
      PlazaModelIcon: true,
      TotpStepUpDialog: { props: ['controller'], template: '<button data-testid="finish-step-up" @click="controller.onVerified()">Verify</button>' },
    },
  }
}

const baseRate = {
  input_cost_per_token: 2e-6,
  output_cost_per_token: 8e-6,
  cache_read_input_token_cost: 0,
  cache_creation_input_token_cost: 0,
}

const rows: PriceRow[] = [
  { model: 'demo-cn', source: 'manual', domestic: 'model', currency: 'CNY', litellm_provider: 'cn', ...baseRate, tariff: { mode: 'per_request', per_request: 0.3 } },
  { model: 'demo-us', source: 'synced', domestic: 'model', currency: 'USD', litellm_provider: 'us', ...baseRate, profile: { tags: ['vision'] } },
  { model: 'next-us', source: 'manual', litellm_provider: 'other', ...baseRate, tariff: { mode: 'token', write_5m: 0 } },
]

const cnySettings = { currency: 'CNY', usdToCnyRate: 7.5 } as const

describe('Price catalog workbench', () => {
  it('previews settlement separately from original price and combines filters', async () => {
    const wrapper = mount(PriceCatalogModels, {
      props: { rows, revision: 4, settlement: cnySettings, busy: false, applyBatch: vi.fn() },
      global: testGlobals(),
    })
    const rowText = (id: string) => wrapper.get(`[data-model="${id}"]`).text()
    expect(rowText('demo-us')).toContain('USD 2')
    expect(rowText('demo-us')).toContain('CNY 15')
    expect(rowText('demo-cn')).toContain('CNY 0.3')
    expect(rowText('demo-cn')).not.toContain('CNY 2.25')
    await wrapper.get('[data-testid="catalog-price-display"]').setValue('original')
    expect(rowText('demo-us')).not.toContain('CNY 15')
    await wrapper.get('[data-testid="catalog-price-display"]').setValue('settlement')
    expect(rowText('demo-us')).toContain('CNY 15')
    expect(rowText('demo-us')).not.toContain('USD 2')
    await wrapper.get('[data-testid="catalog-mode-filter"]').setValue('token')
    await wrapper.get('[data-testid="catalog-currency-filter"]').setValue('USD')
    await wrapper.get('input[type="search"]').setValue('visual')
    expect(wrapper.findAll('[data-model]')).toHaveLength(0)
    await wrapper.get('input[type="search"]').setValue('vision demo')
    expect(wrapper.findAll('[data-model]').map(row => row.attributes('data-model'))).toEqual(['demo-us'])
    await wrapper.get('[aria-label="Estimate the charge for demo-us"]').trigger('click')
    expect(wrapper.emitted('edit')).toEqual([[rows[1], 'quoteTitle']])
    await wrapper.setProps({ settlement: { currency: 'USD', usdToCnyRate: 7.5 } })
    expect(wrapper.find('[data-testid="catalog-price-display"]').exists()).toBe(false)
    expect(rowText('demo-us')).toContain('USD 2')
    wrapper.unmount()
  })

  it('confirms the selected targets before writing and retries only unfinished models', async () => {
    const writer = { edit: vi.fn().mockResolvedValueOnce({}).mockRejectedValueOnce({ reason: 'PRICE_CATALOG_CHANGED' }).mockResolvedValueOnce({}), reset: vi.fn() }
    const applyBatch = vi.fn((batch: Parameters<typeof runPriceBatch>[1]) => runPriceBatch(writer, batch))
    const wrapper = mount(PriceCatalogModels, {
      props: { rows, revision: 4, settlement: cnySettings, busy: false, applyBatch },
      global: testGlobals(),
    })
    const button = (label: string) => wrapper.findAll('button').find(button => button.text() === label)!
    await wrapper.get('[data-testid="catalog-select-page"]').setValue(true)
    await button(en.workbench.copySelected).trigger('click')
    expect(writer.edit).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="batch-source"]').setValue('demo-cn')
    expect(wrapper.get('[role="dialog"] ul').text()).toBe('demo-usnext-us')
    await wrapper.get('#catalog-batch-form').trigger('submit')
    await flushPromises()
    expect(writer.edit.mock.calls).toEqual([
      [4, expect.objectContaining({ model: 'demo-us', provider: 'us', currency: 'CNY', tariff: rows[0].tariff })],
      [5, expect.objectContaining({ model: 'next-us', provider: 'other', currency: 'CNY', tariff: rows[0].tariff })],
    ])
    expect(writer.edit.mock.calls[0][1]).not.toHaveProperty('profile')
    await wrapper.setProps({ revision: 8 })
    await button(en.workbench.retryRemaining).trigger('click')
    expect(wrapper.get('[role="dialog"] ul').text()).toBe('next-us')
    await wrapper.get('#catalog-batch-form').trigger('submit')
    await flushPromises()
    expect(writer.edit.mock.calls[2]).toEqual([8, expect.objectContaining({ model: 'next-us' })])
    wrapper.unmount()
  })

  it('explicitly removes the target tariff when the price source has no tariff', async () => {
    const writer = { edit: vi.fn().mockResolvedValue({}), reset: vi.fn().mockResolvedValue({}) }
    await runPriceBatch(writer, { action: 'copy', source: rows[1], targets: [rows[0]], revision: 4 })
    expect(writer.edit).toHaveBeenCalledWith(4, {
      model: 'demo-cn', provider: 'cn', currency: 'USD', input: 2, output: 8, read: 0, write: 0, clear_tariff: true,
    })
    await runPriceBatch(writer, { action: 'reset', targets: [rows[0], rows[2]], revision: 5 })
    expect(writer.reset.mock.calls).toEqual([[5, 'demo-cn'], [6, 'next-us']])
  })

  it('validates before submitting CNY settlement and retries through step-up using the same settings', async () => {
    const previous = { currency: 'USD', usdToCnyRate: 0 } as const
    settlementAPI.get.mockResolvedValue(previous)
    settlementAPI.update
      .mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' })
      .mockResolvedValueOnce(cnySettings)
    const wrapper = mount(BillingSettlementPanel, {
      props: { settings: previous },
      global: testGlobals(),
    })
    await flushPromises()
    expect(wrapper.emitted('loaded')).toEqual([[previous]])
    await wrapper.findAll('button').find(button => button.text() === en.workbench.settlementConfigure)!.trigger('click')
    await wrapper.get<HTMLInputElement>('input[value="CNY"]').setValue(true)
    const form = wrapper.get('#billing-settlement-form')
    const rate = wrapper.get('[data-testid="settlement-rate"]')
    for (const invalidRate of ['', '0.0000009', '1000001']) {
      await rate.setValue(invalidRate)
      await form.trigger('submit')
      expect(wrapper.get('[role="alert"]').text()).toBe(en.workbench.settlementInvalidRate)
    }
    expect(settlementAPI.update).not.toHaveBeenCalled()
    await rate.setValue('7.5')
    expect(form.text()).toContain('75 CNY')
    await form.trigger('submit')
    await flushPromises()
    await wrapper.get('[data-testid="finish-step-up"]').trigger('click')
    await flushPromises()
    expect(settlementAPI.update.mock.calls).toEqual([[cnySettings], [cnySettings]])
    expect(wrapper.emitted('loaded')?.at(-1)).toEqual([cnySettings])
    expect(wrapper.emitted('saved')).toHaveLength(1)
    wrapper.unmount()
  })
})
