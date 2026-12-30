import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import en from '@/i18n/locales/en/priceCatalog'
import zh from '@/i18n/locales/zh/priceCatalog'
import dashboard from '@/i18n/locales/en/dashboard'
import { describe, expect, it, vi } from 'vitest'
import PriceCatalogView from '../PriceCatalogView.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), apply: vi.fn(), check: vi.fn(), configure: vi.fn(), edit: vi.fn(), quote: vi.fn() }))
vi.mock('@/api/admin/priceCatalog', () => ({ priceCatalogAPI: api }))
vi.mock('@/api/admin/settlementSettings', () => ({ settlementSettingsAPI: { get: async () => ({ currency: 'USD', usdToCnyRate: 0 }) } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))

describe('PriceCatalogView', () => {
  it('keeps the new pricing and settlement notices independent across remounts', async () => {
    const key = 'sub2api:new-feature-notices:v1:1'
    const { globalPriceCatalog, pricingWorkbench, billingSettlement } = NEW_FEATURE_NOTICES
    localStorage.setItem(key, JSON.stringify([globalPriceCatalog]))
    api.get.mockResolvedValue({ managed: true, status: { revision: 1, url: '', minutes: 0, hash: '', pending_hash: '', result: '' }, rows: [], changes: [], reference_sources: [] })
    const show = () => mount(PriceCatalogView, { global: {
      plugins: [createPinia(), createI18n({ legacy: false, locale: 'en', messages: { en: {
        priceCatalog: en, common: { newFeature: 'New', dismissNewFeature: 'Dismiss' },
      } } })],
      stubs: { teleport: true },
    } })
    let page = show()
    const badge = (id: string) => page.findAllComponents(NewFeatureBadge).find(item => item.props('noticeId') === id)!.find('button')
    await flushPromises()
    expect(badge(pricingWorkbench).exists()).toBe(true)
    await badge(pricingWorkbench).trigger('click')
    expect(badge(pricingWorkbench).exists()).toBe(false)
    expect(badge(billingSettlement).exists()).toBe(true)
    await badge(billingSettlement).trigger('click')
    page.unmount()
    page = show()
    await flushPromises()
    expect(badge(pricingWorkbench).exists()).toBe(false)
    expect(badge(billingSettlement).exists()).toBe(false)
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual([globalPriceCatalog, pricingWorkbench, billingSettlement])
    page.unmount()
    localStorage.removeItem(key)
  })

  it.each([
    { locale: 'zh', messages: zh, title: '全局模型配置', list: '模型列表', edit: '编辑模型', url: 'https://models.dev/api.json' },
    { locale: 'en', messages: en, title: 'Global model settings', list: 'Model list', edit: 'Edit model', url: '' },
  ])('groups price source actions separately from model management ($locale)', async ({ locale, messages, title, list, edit, url }) => {
    api.get.mockResolvedValue({
      managed: true, status: { revision: 4, url, hash: '', pending_hash: '', minutes: 60, result: '' },
      rows: [{ model: 'demo', source: 'synced', litellm_provider: 'demo', input_cost_per_token: 1e-6,
        output_cost_per_token: 2e-6, cache_read_input_token_cost: 0, cache_creation_input_token_cost: 0 }],
      changes: [], reference_sources: [],
    })
    const wrapper = mount(PriceCatalogView, { global: {
      plugins: [createI18n({ legacy: false, locale, messages: { [locale]: { priceCatalog: messages } } })],
      stubs: { NewFeatureBadge: true, teleport: true },
    } })
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe(title)
    expect(wrapper.get('[data-testid="catalog-tab"]').text()).toContain(list)
    expect(wrapper.get('[data-model="demo"] button').text()).toBe(edit)
    expect(wrapper.get('header').text()).not.toContain(messages.choose)
    const source = wrapper.get(`section[aria-label="${messages.source}"]`)
    expect(source.text()).toContain(url || messages.disabled)
    const [choose, check] = source.findAll('button')
    expect(choose.text()).toBe(messages.choose)
    expect(check.text()).toBe(messages.check)
    expect(check.attributes('disabled') != null).toBe(!url)
    await choose.trigger('click')
    expect(wrapper.get('[role="dialog"]').text()).toContain(messages.choose)
    expect(wrapper.get<HTMLInputElement>('input[name="catalog-source"]:checked').element.value).toBe(url ? 'modelsDev' : 'custom')
    wrapper.unmount()
  })

  it('selects the public OpenRouter source and applies its quote only after review', async () => {
    const url = 'https://openrouter.ai/api/v1/models'
    const row = { model: 'vendor/output-only', source: 'synced', litellm_provider: 'openrouter', input_cost_per_token: 0,
      output_cost_per_token: 2.3e-7, cache_read_input_token_cost: 0, cache_creation_input_token_cost: 0 }
    const initial = { managed: true, rows: [], changes: [], reference_sources: [],
      status: { revision: 4, url: '', minutes: 60, hash: '', pending_hash: '', result: '' } }
    const configured = { ...initial, status: { ...initial.status, revision: 5, url } }
    const pending = { ...configured, status: { ...configured.status, revision: 6, pending_hash: 'openrouter-snapshot' },
      changes: [{ model: row.model, kind: 'added', after: row, before: null, conflict: false, evidence: [], verification: 'unverified' }] }
    api.get.mockReset().mockResolvedValueOnce(initial).mockResolvedValueOnce(configured).mockResolvedValueOnce(pending)
      .mockResolvedValue({ ...configured, rows: [row] })
    api.apply.mockClear()
    api.configure.mockResolvedValue({ saved: true })
    api.check.mockResolvedValue({ saved: true })
    api.apply.mockResolvedValue({ saved: true })
    localStorage.clear()
    const storageKey = 'sub2api:new-feature-notices:v1:1'
    localStorage.setItem(storageKey, JSON.stringify([NEW_FEATURE_NOTICES.globalPriceCatalog]))
    const show = () => mount(PriceCatalogView, { global: {
      plugins: [createPinia(), createI18n({ legacy: false, locale: 'en', messages: { en: {
        priceCatalog: en, common: { newFeature: 'New', dismissNewFeature: 'Dismiss new feature' },
      } } })],
      stubs: { teleport: true },
    } })
    const wrapper = show()
    const button = (label: string) => wrapper.findAll('button').find(item => item.text() === label)!
    await flushPromises()
    await button(en.choose).trigger('click')
    const dialog = wrapper.get('[role="dialog"]')
    await dialog.get('input[type="search"]').setValue('OpenRouter')
    expect(dialog.text()).toContain(url)
    await dialog.get('input[value="openRouter"]').setValue(true)
    expect(dialog.text()).toContain(en.openRouterHint)
    await dialog.get('[data-testid="new-feature-badge"]').trigger('click')
    expect(dialog.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    await button(en.save).trigger('click')
    await flushPromises()
    expect(api.configure).toHaveBeenCalledWith(4, url, 60)
    expect(api.apply).not.toHaveBeenCalled()
    await button(en.check).trigger('click')
    await flushPromises()
    expect(api.check).toHaveBeenCalledWith(5)
    const apply = wrapper.get('[data-testid="apply-prices"]')
    expect(apply.attributes('disabled')).toBeDefined()
    const source = wrapper.get('[data-model="vendor/output-only"] select')
    expect(source.get('option[value="primary"]').text()).toBe(en.openRouter)
    await source.setValue('primary')
    await apply.trigger('click')
    await flushPromises()
    expect(api.apply).toHaveBeenCalledWith(6, 'openrouter-snapshot', { [row.model]: 'primary' })
    expect(JSON.parse(localStorage.getItem(storageKey) ?? '[]')).toEqual([
      NEW_FEATURE_NOTICES.globalPriceCatalog, NEW_FEATURE_NOTICES.openRouterPriceSource,
    ])
    wrapper.unmount()
    const reopened = show()
    await flushPromises()
    await reopened.findAll('button').find(item => item.text() === en.choose)!.trigger('click')
    const restored = reopened.get('[role="dialog"]')
    expect(restored.get<HTMLInputElement>('input[name="catalog-source"]:checked').element.value).toBe('openRouter')
    expect(restored.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    reopened.unmount()
  })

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
  it('requires explicit removal for saved settings and supports undo before saving', async () => {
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
    const clearProfile = wrapper.get('[data-testid="clear-profile"]')
    await clearProfile.trigger('click')
    expect(wrapper.get('[role=status][data-clear-warning]').text()).toContain('profile')
    await clearProfile.trigger('click')
    expect(wrapper.get<HTMLInputElement>('[data-testid="profile-name"]').element.value).toBe('Saved')
    await clearProfile.trigger('click')
    await wrapper.get('[data-testid="catalog-tab-tariffTitle"]').trigger('click')
    await wrapper.get('[data-testid="clear-tariff"]').trigger('click')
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
  it('shows fixed prices and time zones and searches public names, endpoints and tags', async () => {
    const card = {
      source: 'manual', litellm_provider: 'provider', input_cost_per_token: 0, output_cost_per_token: 0,
      cache_read_input_token_cost: 0, cache_creation_input_token_cost: 0,
    }
    const rows = [
      { ...card, model: 'fixed', domestic: 'model', tariff: { mode: 'per_request', per_request: 2.5 },
        profile: { display_name: 'Demo', tags: ['vision'], endpoints: ['/v1/responses'] } },
      { ...card, model: 'scheduled', tariff: { mode: 'expression', timezone: 'Asia/Shanghai', expression: 'secret' } },
    ]
    api.get.mockResolvedValue({ managed: true, status: { revision: 1, url: '', hash: '', result: '' }, rows, changes: [] })
    const wrapper = mount(PriceCatalogView, { global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { priceCatalog: en } } })],
      stubs: { NewFeatureBadge: true, BaseDialog: true },
    } })
    await flushPromises()
    const fixed = wrapper.get('[data-model="fixed"]')
    expect(fixed.get('td[colspan="4"]').text()).toContain('CNY 2.5')
    expect(fixed.findAll('td.numeric')).toHaveLength(1)
    const scheduled = wrapper.get('[data-model="scheduled"]')
    expect(scheduled.get('td[colspan="4"]').text()).toContain('Asia/Shanghai')
    expect(scheduled.text()).not.toContain('secret')
    for (const query of ['Demo', 'VISION', '/v1/responses']) {
      await wrapper.get('input[type="search"]').setValue(query)
      expect(wrapper.findAll('tbody tr')).toHaveLength(1)
      expect(wrapper.get('tbody').text()).toContain('fixed')
    }
    wrapper.unmount()
  })

  it('saves profile edits on a synced image model without a price override', async () => {
    api.edit.mockClear()
    api.edit.mockResolvedValue({})
    const row = {
      model: 'only-images', source: 'synced', litellm_provider: 'demo', image_only: true,
      input_cost_per_token: 0, output_cost_per_token: 0, cache_read_input_token_cost: 0, cache_creation_input_token_cost: 0,
    }
    api.get.mockResolvedValue({ managed: true, status: { revision: 12, url: '', hash: '', result: '' }, rows: [row], changes: [] })
    const wrapper = mount(PriceCatalogView, { global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { priceCatalog: en } } })],
      stubs: { NewFeatureBadge: true, BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } },
    } })
    await flushPromises()
    await wrapper.get('[data-model="only-images"] button').trigger('click')
    await wrapper.get('[data-testid="catalog-profile-editor"] input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-testid="profile-name"]').setValue('Test vision')
    await wrapper.get('[data-testid="profile-provider"]').setValue('Demo provider')
    expect(wrapper.find('[data-testid="catalog-profile-only"]').exists()).toBe(true)
    await wrapper.get('#global-price-edit').trigger('submit')
    await flushPromises()
    expect(api.edit).toHaveBeenCalledWith(12, {
      model: 'only-images', profile_only: true,
      profile: { display_name: 'Test vision', provider: 'Demo provider', status: 'active' },
    })
    wrapper.unmount()
  })

  it('only sends applicable fields after switching modes and keeps storage separate in previews', async () => {
    api.quote.mockClear()
    api.quote.mockResolvedValue({ amount: 3, base: 1, storage: 2, currency: 'USD' })
    api.get.mockResolvedValue({ managed: true, status: { revision: 9, url: '', hash: '', result: '' }, rows: [], changes: [] })
    const wrapper = mount(PriceCatalogView, { global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { priceCatalog: en } } })],
      stubs: { NewFeatureBadge: true, BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } },
    } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === en.add)!.trigger('click')
    await wrapper.get('#global-price-edit input').setValue('demo-model')
    await wrapper.get('[data-testid="catalog-tab-tariffTitle"]').trigger('click')
    await wrapper.get('[data-testid="catalog-tariff-editor"] input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-testid="tariff-audio_input"]').setValue('1')
    await wrapper.get('[data-testid="tariff-storage_per_hour"]').setValue('2')
    await wrapper.get('[data-testid="usage-storage"]').setValue('1000000')
    await wrapper.get('[data-testid="usage-ai"]').setValue('1000000')
    await wrapper.get('[data-testid="tariff-mode"]').setValue('per_request')
    expect(wrapper.find('[data-testid="tariff-audio_input"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="usage-ai"]').exists()).toBe(false)
    const quote = wrapper.findAll('button').find(button => button.text() === en.quoteButton)!
    await quote.trigger('click')
    expect(api.quote).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="tariff-per_request"]').setValue('0.05')
    await wrapper.get('[data-testid="catalog-tab-quoteTitle"]').trigger('click')
    await quote.trigger('click')
    await flushPromises()
    expect(api.quote.mock.calls[0][0]).toMatchObject({ tariff: { mode: 'per_request', per_request: 0.05 } })
    expect(api.quote.mock.calls[0][0].usage).toEqual({ requests: 1 })
    expect(api.quote.mock.calls[0][0].tariff).not.toHaveProperty('audio_input')
    expect(api.quote.mock.calls[0][0]).not.toHaveProperty('storage_token_hours')
    await wrapper.get('[data-testid="tariff-mode"]').setValue('token')
    await quote.trigger('click')
    await flushPromises()
    expect(api.quote.mock.calls[1][0].tariff).toEqual({ mode: 'token', audio_input: 1, storage_per_hour: 2 })
    expect(api.quote.mock.calls[1][0].storage_token_hours).toBe(1000000)
    expect(wrapper.text()).toContain(en.storageSubtotal)
    wrapper.unmount()
  })
  it('reopens the saved profile and explicit zero, keeping inherited fields live and out of the payload', async () => {
    api.edit.mockClear()
    const row = {
      model: 'demo', source: 'synced', litellm_provider: 'openai', facts: { vendor: 'Google', context_tokens: 8000 },
      input_cost_per_token: 2e-6, output_cost_per_token: 8e-6, input_cost_per_image_token: 7e-6,
      cache_read_input_token_cost: 0.5e-6, cache_creation_input_token_cost: 3e-6,
    }
    const profile = { display_name: 'My demo', status: 'active' }
    const tariff = { mode: 'token', write_5m: 0, audio_output: 4 }
    const catalog = { managed: true, status: { revision: 8, url: '', hash: '', result: '' }, rows: [row], changes: [] }
    api.get.mockResolvedValueOnce(catalog).mockResolvedValue({
      ...catalog, status: { ...catalog.status, revision: 9 }, rows: [{ ...row, source: 'manual', profile, tariff }],
    })
    api.edit.mockResolvedValue({ saved: true })
    const wrapper = mount(PriceCatalogView, { global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { ...dashboard, priceCatalog: en } } })],
      stubs: { NewFeatureBadge: true, BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } },
    } })
    const open = () => wrapper.get('[data-model="demo"] button').trigger('click')
    const field = (id: string) => wrapper.get<HTMLInputElement>(`[data-testid="${id}"]`)
    await flushPromises()
    await open()
    await wrapper.get('[data-testid="catalog-profile-editor"] input[type="checkbox"]').setValue(true)
    expect(field('profile-name').element.value).toBe('demo')
    expect(field('profile-provider').element.value).toBe('Google')
    await field('profile-name').setValue('My demo')
    await field('catalog-tab-tariffTitle').trigger('click')
    await wrapper.get('[data-testid="catalog-tariff-editor"] input[type="checkbox"]').setValue(true)
    for (const [key, expected] of Object.entries({ write_5m: 3, image_input: 2, audio_cached: 0.5, audio_output: 8 })) {
      expect(field('tariff-' + key).element.value).toBe(String(expected))
    }
    await field('tariff-write_5m').setValue('0')
    await field('tariff-audio_output').setValue('4')
    await wrapper.get('#global-price-edit').trigger('submit')
    await flushPromises()
    expect(api.edit.mock.lastCall).toEqual([8, { model: 'demo', provider: 'openai', input: 2, output: 8, read: 0.5, write: 3, profile, tariff }])
    await open()
    expect(field('profile-name').element.value).toBe('My demo')
    expect(field('profile-provider').element.value).toBe('Google')
    await field('catalog-tab-tariffTitle').trigger('click')
    expect(field('tariff-write_5m').element.value).toBe('0')
    expect(field('tariff-audio_output').element.value).toBe('4')
    await field('base-output').setValue('9')
    expect(field('tariff-image_output').element.value).toBe('9')
    expect(field('tariff-audio_output').element.value).toBe('4')
    await field('tariff-audio_output').setValue('')
    await field('tariff-audio_output').trigger('blur')
    expect(field('tariff-audio_output').element.value).toBe('9')
    await wrapper.get(`button[aria-label*="${en.write5m}"]`).trigger('click')
    expect(field('tariff-write_5m').element.value).toBe('3')
    await wrapper.get('#global-price-edit').trigger('submit')
    await flushPromises()
    expect(api.edit.mock.lastCall).toEqual([9, {
      model: 'demo', provider: 'openai', input: 2, output: 9, read: 0.5, write: 3, profile, tariff: { mode: 'token' },
    }])
    wrapper.unmount()
  })
  it('shows detected specifications, stores only changed ones and finds models without any', async () => {
    api.edit.mockClear()
    const card = { source: 'synced', litellm_provider: 'demo', input_cost_per_token: 1e-6, output_cost_per_token: 2e-6, cache_read_input_token_cost: 0, cache_creation_input_token_cost: 0 }
    const rows = [
      { ...card, model: 'known', tariff: { mode: 'token', write_5m: 0 }, input_cost_per_image_token: 0.000002, facts: { vendor: 'Demo', context_tokens: 200000, input: ['text'], output: ['text'], capabilities: ['tools'] }, profile: { status: 'active', max_output_tokens: 5 } },
      { ...card, model: 'unknown', facts: { vendor: 'Demo' } },
      { ...card, model: 'filled', facts: {}, profile: { context_tokens: 9 } },
    ]
    api.get.mockResolvedValue({managed:true, status:{revision:4,url:'',hash:'',pending_hash:'',minutes:0,result:''},rows,changes:[],reference_sources:[]})
    const wrapper = mount(PriceCatalogView, { global: {
      plugins: [createI18n({ legacy:false, locale:'en', messages:{en:{...dashboard,priceCatalog:en}} })],
      stubs: { NewFeatureBadge:true, BaseDialog:{props:['show'],template:'<div v-if="show"><slot /><slot name="footer" /></div>'} }
    } })
    await flushPromises()
    await wrapper.get('[data-testid="missing-facts"]').setValue(true)
    expect(wrapper.findAll('tbody tr').map(row => row.attributes('data-model'))).toEqual(['unknown'])
    await wrapper.get('[data-testid="missing-facts"]').setValue(false)

    await wrapper.get('[data-model="known"] button').trigger('click')
    expect(wrapper.get<HTMLInputElement>('[data-testid="profile-context_tokens"]').element.value).toBe('200000')
    expect(wrapper.get<HTMLInputElement>('[data-testid="profile-max_output_tokens"]').element.value).toBe('5')
    expect(wrapper.get<HTMLInputElement>('[data-testid="profile-provider"]').element.value).toBe('Demo')
    expect(wrapper.get<HTMLInputElement>('[data-testid="tariff-write_5m"]').element.value).toBe('0')
    expect(wrapper.get<HTMLInputElement>('[data-testid="tariff-image_input"]').element.value).toBe('1')
    const tools = wrapper.get('[data-testid="profile-capabilities-tools"]')
    expect(tools.attributes('aria-pressed')).toBe('true')
    await wrapper.get('[data-testid="profile-capabilities-reasoning"]').trigger('click')
    await wrapper.get('[data-testid="profile-input-image"]').trigger('click')
    await wrapper.get('[data-testid="profile-reset-input"]').trigger('click')
    await wrapper.get('[data-testid="profile-max_output_tokens"]').setValue('1.5')
    await wrapper.get('#global-price-edit').trigger('submit')
    expect(api.edit).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain(en.invalidLimit)
    await wrapper.get('[data-testid="profile-max_output_tokens"]').setValue('8000')
    await wrapper.get('#global-price-edit').trigger('submit')
    await flushPromises()
    expect(api.edit).toHaveBeenCalledWith(4, {
      model: 'known', profile_only: true, profile: { status: 'active', max_output_tokens: 8000, capabilities: ['tools', 'reasoning'] }
    })
    wrapper.unmount()
  })
})
