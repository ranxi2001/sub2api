import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en/priceCatalog'
import { describe, expect, it, vi } from 'vitest'
import PriceCatalogView from '../PriceCatalogView.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), apply: vi.fn(), edit: vi.fn(), quote: vi.fn() }))
vi.mock('@/api/admin/priceCatalog', () => ({ priceCatalogAPI: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))

describe('PriceCatalogView', () => {
  it('can save one disputed reference price and a sole primary quote while leaving other rows untouched', async () => {
    const primary = {
      source: 'synced',
      litellm_provider: 'demo',
      input_cost_per_token: 1e-6,
      output_cost_per_token: 2e-6,
      cache_read_input_token_cost: 0,
      cache_creation_input_token_cost: 0,
    }
    const referenceURL = 'https://models.dev/api.json'
    const rows = ['a', 'b', 'c'].map((model, i) => ({
      model,
      kind: 'added',
      before: null,
      after: primary,
      conflict: false,
      verification: i === 0 ? 'different' : 'unverified',
      evidence:
        i === 0
          ? [{ url: referenceURL, status: 'different', price: { ...primary, output_cost_per_token: 3e-6 } }]
          : [],
    }))
    api.get.mockResolvedValue({
      managed: true,
      status: {
        revision: 7,
        url: 'https://example.org/prices.json',
        hash: 'old',
        pending_hash: 'snapshot',
        minutes: 60,
        result: '',
      },
      rows: [],
      changes: rows,
      reference_sources: [],
    })
    api.apply.mockResolvedValue({ saved: true })
    const wrapper = mount(PriceCatalogView, {
      global: {
        plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { priceCatalog: en } } })],
        stubs: { AppLayout: { template: '<div><slot /></div>' }, NewFeatureBadge: true, BaseDialog: true },
      },
    })
    await flushPromises()
    await wrapper.get('[data-testid="diff-tab"]').trigger('click')
    const button = wrapper.get('[data-testid="apply-prices"]')
    expect(button.attributes('disabled')).toBeDefined()
    await wrapper.get('[data-model="a"] select').setValue(referenceURL)
    await wrapper.get('[data-model="b"] select').setValue('primary')
    expect(button.attributes('disabled')).toBeUndefined()
    await button.trigger('click')
    await flushPromises()
    expect(api.apply).toHaveBeenCalledWith(7, 'snapshot', { a: referenceURL, b: 'primary' })
    wrapper.unmount()
  })
  it('preserves explicit free tariff values and quotes without saving', async () => {
    api.get.mockResolvedValue({managed:true, status:{revision:4,url:'',hash:'',pending_hash:'',minutes:0,result:''},rows:[],changes:[],reference_sources:[]})
    api.quote.mockResolvedValue({amount:0.5,base:1,currency:'USD'})
    api.edit.mockResolvedValue({})
    const wrapper = mount(PriceCatalogView, { global: {
      plugins: [createI18n({ legacy:false, locale:'en', messages:{en:{priceCatalog:en}} })],
      stubs: { NewFeatureBadge:true, BaseDialog:{props:['show'],template:'<div v-if="show"><slot /><slot name="footer" /></div>'} }
    } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === en.add)!.trigger('click')
    const form = wrapper.get('#global-price-edit')
    const inputs = form.findAll('input')
    await inputs[0].setValue('example-model')
    await wrapper.get('[data-testid="catalog-profile-editor"] input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-testid="catalog-tariff-editor"] input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-testid="tariff-write_5m"]').setValue('0')
    await wrapper.get('[data-testid="tariff-write_30m"]').setValue('0.1')
    await wrapper.get('[data-testid="tariff-write_12h"]').setValue('0.2')
    await wrapper.get('[data-testid="usage-p"]').setValue('1000')
    await wrapper.get('[data-testid="usage-cc30m"]').setValue('3')
    await wrapper.get('[data-testid="profile-icon"]').setValue('https://example.test/icon.svg')
    await wrapper.findAll('button').find(button => button.text() === en.quoteButton)!.trigger('click')
    expect(api.quote).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain(en.invalidIcon)
    await wrapper.get('[data-testid="profile-icon"]').setValue('openai')
    await wrapper.findAll('button').find(button => button.text() === en.quoteButton)!.trigger('click')
    await flushPromises()
    expect(api.quote).toHaveBeenCalledWith(expect.objectContaining({model:'example-model',tariff:{mode:'token',write_5m:0,write_30m:0.1,write_12h:0.2},usage:expect.objectContaining({p:1000,c:0,cc30m:3,requests:1})}))
    expect(api.edit).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('USD 0.5')
    await form.trigger('submit'); await flushPromises()
    expect(api.edit).toHaveBeenCalledWith(4, expect.objectContaining({model:'example-model',tariff:{mode:'token',write_5m:0,write_30m:0.1,write_12h:0.2}}))
    wrapper.unmount()
  })
  it('validates an expression with an explicit time without saving', async () => {
    api.quote.mockClear(); api.edit.mockClear()
    api.get.mockResolvedValue({managed:true, status:{revision:4,url:'',hash:'',pending_hash:'',minutes:0,result:''},rows:[],changes:[],reference_sources:[]})
    api.quote.mockResolvedValue({amount:0.1,base:0.2,currency:'CNY'})
    const wrapper = mount(PriceCatalogView, { global: {
      plugins: [createI18n({ legacy:false, locale:'en', messages:{en:{priceCatalog:en}} })],
      stubs: { NewFeatureBadge:true, BaseDialog:{props:['show'],template:'<div v-if="show"><slot /><slot name="footer" /></div>'} }
    } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === en.add)!.trigger('click')
    await wrapper.get('#global-price-edit input').setValue('expression-model')
    await wrapper.get('[data-testid="catalog-tariff-editor"] input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-testid="tariff-mode"]').setValue('expression')
    await wrapper.get('[data-testid="tariff-timezone"]').setValue('Invalid/Timezone')
    await wrapper.findAll('button').find(button => button.text() === en.peakTemplate)!.trigger('click')
    await wrapper.findAll('button').find(button => button.text() === en.quoteButton)!.trigger('click')
    expect(api.quote).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain(en.invalidExpression)
    await wrapper.get('[data-testid="tariff-timezone"]').setValue('Asia/Shanghai')
    await wrapper.get('[data-testid="usage-cc12h"]').setValue('7')
    await wrapper.get('[data-testid="quote-at"]').setValue('2026-12-21T08:30')
    await wrapper.findAll('button').find(button => button.text() === en.quoteButton)!.trigger('click')
    await flushPromises()
    expect(api.quote).toHaveBeenCalledWith(expect.objectContaining({tariff:{mode:'expression',timezone:'Asia/Shanghai',expression:'choose(hour<8,base*0.5,base)'},usage:expect.objectContaining({cc12h:7,requests:1}),at:new Date('2026-12-21T08:30').toISOString()}))
    expect(api.edit).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('CNY 0.1')
    await wrapper.get('[data-testid="usage-cc12h"]').setValue('8')
    expect(wrapper.text()).not.toContain('CNY 0.1')
    wrapper.unmount()
  })
  it('sends explicit clear flags when existing profile and tariff are unchecked', async () => {
    api.edit.mockClear()
    const row = {model:'saved-model', source:'manual', litellm_provider:'openai', input_cost_per_token:0, output_cost_per_token:0, cache_read_input_token_cost:0, cache_creation_input_token_cost:0, profile:{display_name:'Saved'}, tariff:{mode:'per_request',per_request:0.1}}
    api.get.mockResolvedValue({managed:true, status:{revision:4,url:'',hash:'',pending_hash:'',minutes:0,result:''},rows:[row],changes:[],reference_sources:[]})
    api.edit.mockResolvedValue({})
    const wrapper = mount(PriceCatalogView, { global: {
      plugins:[createI18n({legacy:false,locale:'en',messages:{en:{priceCatalog:en}}})],
      stubs:{NewFeatureBadge:true,BaseDialog:{props:['show'],template:'<div v-if="show"><slot /><slot name="footer" /></div>'}}
    } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === en.edit)!.trigger('click')
    await wrapper.get('[data-testid="catalog-profile-editor"] input[type="checkbox"]').setValue(false)
    await wrapper.get('[data-testid="catalog-tariff-editor"] input[type="checkbox"]').setValue(false)
    await wrapper.get('#global-price-edit').trigger('submit'); await flushPromises()
    expect(api.edit).toHaveBeenCalledWith(4, expect.objectContaining({model:'saved-model',clear_profile:true,clear_tariff:true}))
    expect(api.edit.mock.calls[0][1]).not.toHaveProperty('profile')
    expect(api.edit.mock.calls[0][1]).not.toHaveProperty('tariff')
    wrapper.unmount()
  })
  it('quotes fixed per-request pricing with zero token prices and default request count', async () => {
    api.quote.mockClear(); api.edit.mockClear()
    api.get.mockResolvedValue({managed:true,status:{revision:4,url:'',hash:'',pending_hash:'',minutes:0,result:''},rows:[],changes:[],reference_sources:[]})
    api.quote.mockResolvedValue({amount:0.2,base:0.2,currency:'CNY'})
    const wrapper = mount(PriceCatalogView, { global: {
      plugins:[createI18n({legacy:false,locale:'en',messages:{en:{priceCatalog:en}}})],
      stubs:{NewFeatureBadge:true,BaseDialog:{props:['show'],template:'<div v-if="show"><slot /><slot name="footer" /></div>'}}
    } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === en.add)!.trigger('click')
    await wrapper.get('#global-price-edit input').setValue('fixed-model')
    await wrapper.get('[data-testid="catalog-tariff-editor"] input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-testid="tariff-mode"]').setValue('per_request')
    await wrapper.get('[data-testid="tariff-per_request"]').setValue('0.2')
    await wrapper.findAll('button').find(button => button.text() === en.quoteButton)!.trigger('click'); await flushPromises()
    expect(api.quote).toHaveBeenCalledWith(expect.objectContaining({input:0,output:0,tariff:{mode:'per_request',per_request:0.2},usage:expect.objectContaining({requests:1})}))
    expect(wrapper.text()).toContain('CNY 0.2')
    expect(api.edit).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
