import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import type { BillingMode } from '@/constants/channel'
import { defaultPlazaCurrencySettings } from '@/utils/plazaCurrency'
import zh from '@/i18n/locales/zh/dashboard'
import en from '@/i18n/locales/en/dashboard'
import zhCore from '@/i18n/locales/zh/core'
import enCore from '@/i18n/locales/en/core'
import Pagination from '@/components/common/Pagination.vue'
import ModelPlazaContent from '../ModelPlazaContent.vue'
import PlazaCatalog from '../PlazaCatalog.vue'
import { buildCatalog, summarizeOffer } from '../plazaCatalog'

enableAutoUnmount(afterEach)
vi.mock('@vueuse/core', async importOriginal => {
  const { ref } = await import('vue')
  return { ...await importOriginal<typeof import('@vueuse/core')>(), useMediaQuery: () => ref(true) }
})
const copy = vi.hoisted(() => vi.fn())
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: copy }) }))
vi.mock('../PlazaPerformancePanel.vue', () => ({
  __esModule: true,
  default: { name: 'PerformanceStub', props: ['groupId', 'model'], template: '<div data-performance-panel />' }
}))

function model(name = 'demo', mode: BillingMode = 'token', platform = 'openai'): PlazaModel {
  return {
    name, platform, official_pricing: null,
    pricing: {
      billing_mode: mode, input_price: 4e-6, output_price: 8e-6, cache_read_price: 0, cache_write_price: null,
      image_input_price: null, image_output_price: null, per_request_price: 0.3, intervals: []
    }
  }
}

function group(id: number, models: PlazaModel[] = [model()]): ModelPlazaGroup {
  return {
    id, name: `Group ${id}`, description: '', platform: 'composite', subscription_type: 'standard',
    rate_multiplier: id, peak_rate_enabled: false, peak_start: '', peak_end: '', peak_rate_multiplier: 1,
    is_exclusive: false, image_rate_independent: false, image_rate_multiplier: 1,
    video_rate_independent: false, video_rate_multiplier: 1, long_context_pricing_enabled: true, models
  }
}

function plazaGlobal(locale = 'zh') {
  return {
    plugins: [createPinia(), createI18n({ legacy: false, locale, messages: {
      zh: { ...zhCore, ...zh }, en: { ...enCore, ...en }
    } })],
    stubs: {
      teleport: true, Icon: true, PlatformIcon: true, PlazaFilterBar: true, RouterLink: true,
      GroupBadge: { props: ['name'], template: '<span>{{ name }}</span>' }
    }
  }
}

function render(groups: ModelPlazaGroup[], locale = 'zh') {
  return mount(PlazaCatalog, {
    props: { entries: buildCatalog(groups), search: '' },
    global: plazaGlobal(locale)
  })
}

const compact = (text: string) => text.replace(/\s+/g, '')

describe('Catalog profile and tariff visibility', () => {
  it('applies a channel schedule to global fixed rates in both the card and group details', async () => {
    const fixed = model('metered-call', 'per_request')
    fixed.tariff_mode = 'per_request'
    fixed.time_pricing = { timezone: 'UTC', periods: [{ start_time: '01:00', end_time: '03:00', multiplier: 0.5 }] }
    const wrapper = render([group(2, [fixed])])
    const card = wrapper.get('[data-model-card]')
    expect(card.text()).toContain('$0.60')
    await card.get('select[data-period]').setValue('1')
    expect(card.text()).toContain('$0.30')
    await card.get('button.w-full').trigger('click')
    const offer = wrapper.get('[data-plaza-offer]')
    expect(offer.text()).toContain('01:00')
    expect(offer.text()).toContain('$0.30')
    expect(offer.text()).toContain('$0.60')
  })

  it('names what a price of a custom interface pays for', async () => {
    const video = { ...model('video-1', 'per_request'), tariff_mode: 'per_request' as const, price_unit: 'second' as const }
    const card = render([group(1, [video])], 'en').get('[data-model-card]')
    expect(card.text()).toContain('$0.30')
    expect(card.text()).toContain('/ second')
    expect(card.text()).not.toContain('/ request')
  })

  it('keeps explicit zeroes and custom cache durations and separates default media rates from group prices', async () => {
    const m = model('voice')
    m.tariff_mode = 'token'
    m.pricing!.cache_write_price = 3e-6
    m.token_rates = {
      write_5m: 0, write_1h: 7e-6, audio_input: 2e-6, audio_cached: 0,
      audio_output: 6e-6, image_cached: 9e-6, storage_per_hour: 0.5e-6
    }
    m.default_pricing = { ...m.pricing! }
    m.default_token_rates = { write_30m: 1e-6, write_12h: 8e-6, audio_input: 1e-6 }
    const wrapper = render([group(2, [m])])
    const card = wrapper.get('[data-model-card]')
    expect(compact(card.get('dl.catalog-period').findAll('dd').at(-1)!.text())).toBe('$6.00$0.00（5分钟）$14.00（1小时）')
    await card.get('button[aria-label*="voice"].w-full').trigger('click')
    const base = compact(wrapper.get('[data-plaza-default]').text())
    const offer = compact(wrapper.get('[data-plaza-offer]').text())
    expect(base).toContain('$1.00（30分钟）$8.00（12小时）')
    expect(base).not.toContain('音频缓存读取')
    expect(base).toContain('音频输入Token$1.00')
    expect(offer).toContain('音频输入Token$4.00')
    expect(offer).toContain('音频缓存读取$0.00')
    expect(offer).toContain('图片缓存读取$18.00')
    expect(offer).toContain('缓存存储/小时$1.00')
    expect(offer).not.toContain('12小时')
    const [entry] = buildCatalog([group(1, [{ ...m, token_rates: {} }])])
    expect(summarizeOffer(entry.offers[0], 1e6)[3].lines).toEqual([{ value: '$3.00', qualifier: '' }])
  })

  it('shows profiles and rule pricing, filters hidden models and keeps per-request prices', async () => {
    const expression = { ...model('expression-model'), tariff_mode:'expression' as const, profile:{display_name:'Friendly model',description:'A useful model',tags:['vision'],endpoints:['/v1/responses'],status:'preview' as const}, tariff:{expression:'SECRET_FORMULA'} }
    const hidden = { ...model('hidden-model'), profile:{status:'hidden' as const} }
    const fixed = { ...model('fixed-model', 'per_request'), tariff_mode:'per_request' as const }
    const entries = buildCatalog([group(1, [expression, hidden, fixed])])
    expect(entries.map(entry => entry.name)).toEqual(['expression-model', 'fixed-model'])
    expect(summarizeOffer(entries[0].offers[0], 1_000_000)).toEqual([])
    expect(summarizeOffer(entries[1].offers[0], 1_000_000)[0].lines.length).toBeGreaterThan(0)
    const wrapper = render([group(1, [expression, hidden, fixed])], 'en')
    const cards = wrapper.findAll('[data-model-card]')
    const card = cards.find(item => item.text().includes('Friendly model'))!
    expect(card.text()).toContain('A useful model')
    expect(card.text()).toContain('vision')
    expect(card.text()).toContain('Preview')
    expect(card.text().match(/Priced by formula/g)).toHaveLength(1)
    await wrapper.setProps({ search: '/v1/responses' })
    expect(wrapper.findAll('[data-model-card]')).toHaveLength(1)
    expect(card.text()).toContain('Priced by formula')
    expect(card.find('.catalog-period').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('hidden-model')
    expect(wrapper.text()).not.toContain('SECRET_FORMULA')
    await card.get('button[aria-label^="View pricing and specs"]').trigger('click')
    expect(wrapper.text()).toContain('/v1/responses')
    expect(wrapper.text()).toContain('Priced by formula')
    expect(wrapper.text()).not.toContain('SECRET_FORMULA')
  })
})

describe('Model Plaza group performance', () => {
  const pricesTab = '[role="tab"][data-plaza-tab="prices"]'
  const statusTab = '[role="tab"][data-plaza-tab="status"]'
  const activePanel = '[role="tabpanel"]:not([hidden])'

  it('keeps V1 unchanged even if a stale response advertises performance', async () => {
    const response = { description: '', groups: [group(7, [model('first'), model('second')])] }
    const wrapper = mount(ModelPlazaContent, {
      props: { mode: 'v1', loading: false, response },
      global: plazaGlobal()
    })
    expect(wrapper.find('[data-plaza-performance]').exists()).toBe(false)
    await wrapper.setProps({ response: { ...response, performance_enabled: true } })
    expect(wrapper.find('[data-plaza-tab], [data-plaza-performance], [data-performance-panel], .group-link').exists()).toBe(false)
    expect(wrapper.findAll('[data-model-name]')).toHaveLength(2)
  })

  it.each(['grid', 'table'])('opens status first for the displayed V2 group and exact model from the %s', async layout => {
    const selected = model('Demo-X', 'token', 'gemini')
    const groups = [group(11, [{ ...selected, pricing: null }]), group(22, [model('other'), selected])]
    const wrapper = mount(ModelPlazaContent, {
      props: { mode: 'v2', loading: false, response: { description: '', groups, performance_enabled: true } },
      global: plazaGlobal()
    })
    await flushPromises()
    if (layout === 'table') await wrapper.get('button[aria-label="表格视图"]').trigger('click')
    const link = wrapper.get(layout === 'table' ? 'tbody .group-link' : '[data-model-card] .group-link')
    expect(link.text()).toContain('Group 22')
    expect(wrapper.find('[data-performance-panel]').exists()).toBe(false)
    await link.trigger('click')
    await flushPromises()
    expect(wrapper.get(statusTab).attributes('aria-selected')).toBe('true')
    expect(wrapper.get('[role=dialog]').find('[data-plaza-default], [data-plaza-offer], table').exists()).toBe(false)
    const toggles = wrapper.get(activePanel).findAll('[data-plaza-performance]')
    expect(toggles.map(toggle => toggle.attributes('aria-expanded'))).toEqual(['true', 'true'])
    const panels = wrapper.findAllComponents({ name: 'PerformanceStub' })
    expect(panels.map(panel => panel.props())).toMatchObject([
      { groupId: 22, model: { name: 'Demo-X', platform: 'gemini' } },
      { groupId: 11, model: { name: 'Demo-X', platform: 'gemini' } }
    ])
    await wrapper.get(pricesTab).trigger('click')
    expect(wrapper.get(activePanel).findAll('[data-plaza-offer]')).toHaveLength(2)
    expect(wrapper.get(activePanel).find('[data-performance-panel]').exists()).toBe(false)
    await wrapper.setProps({ response: { description: '', groups, performance_enabled: false } })
    expect(wrapper.find('.group-link, [data-plaza-tab="status"], [data-plaza-performance], [data-performance-panel]').exists()).toBe(false)
  })

  it('opens prices first and preserves each group’s expanded state only while the drawer stays open', async () => {
    const wrapper = render([group(1), group(2)])
    await wrapper.setProps({ performanceEnabled: true })
    expect(wrapper.find('[data-performance-panel]').exists()).toBe(false)
    const open = () => wrapper.get('button[aria-label="查看 demo 的价格与资料"]').trigger('click')
    await open()
    await flushPromises()
    expect(wrapper.findAll('[role=dialog] [role=tab]').map(tab => tab.text())).toEqual(['价格与资料', '怎么调用', '分组状态'])
    expect(wrapper.get(pricesTab).attributes('aria-selected')).toBe('true')
    expect(wrapper.get(activePanel).findAll('[data-plaza-offer]')).toHaveLength(2)
    expect(wrapper.find('[data-performance-panel], [data-plaza-performance]').exists()).toBe(false)

    await wrapper.get(statusTab).trigger('click')
    await flushPromises()
    expect(wrapper.get(activePanel).find('[data-plaza-default], [data-plaza-offer], table').exists()).toBe(false)
    expect(wrapper.get(activePanel).findAll('[data-performance-panel]')).toHaveLength(2)
    const toggle = wrapper.get(activePanel).findAll('[data-plaza-performance]')[1]
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    const remaining = wrapper.getComponent({ name: 'PerformanceStub' })
    expect(remaining.props('groupId')).toBe(1)
    await wrapper.get(pricesTab).trigger('click')
    expect(wrapper.findAll('[role=tabpanel][hidden] [data-performance-panel]')).toHaveLength(1)
    await wrapper.get(statusTab).trigger('click')
    expect(wrapper.get('[data-performance-panel]').element).toBe(remaining.element)
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-performance-panel]')).toHaveLength(2)

    await wrapper.get('button[aria-label="Close modal"]').trigger('click')
    expect(wrapper.find('[role=dialog]').exists()).toBe(false)
    await open()
    await flushPromises()
    expect(wrapper.get(pricesTab).attributes('aria-selected')).toBe('true')
    expect(wrapper.find('[data-performance-panel]').exists()).toBe(false)
  })

  it('opens prices from the V2 table and supports keyboard selection and focus', async () => {
    const wrapper = mount(PlazaCatalog, {
      attachTo: document.body,
      props: { entries: buildCatalog([group(1)]), search: '', performanceEnabled: true },
      global: plazaGlobal()
    })
    await wrapper.get('button[aria-label="表格视图"]').trigger('click')
    await wrapper.get('tbody button').trigger('click')
    await flushPromises()
    const prices = wrapper.get<HTMLButtonElement>(pricesTab)
    const status = wrapper.get<HTMLButtonElement>(statusTab)
    const usage = wrapper.get<HTMLButtonElement>('[data-plaza-tab="usage"]')
    expect(prices.attributes('aria-selected')).toBe('true')
    expect(wrapper.find('[data-performance-panel]').exists()).toBe(false)
    prices.element.focus()
    for (const [from, key, to] of [
      [prices, 'ArrowRight', usage], [usage, 'ArrowLeft', prices],
      [prices, 'ArrowLeft', status], [status, 'ArrowRight', prices],
      [prices, 'End', status], [status, 'Home', prices]
    ] as const) {
      await from.trigger('keydown', { key })
      await flushPromises()
      expect(document.activeElement).toBe(to.element)
      expect(from.attributes('aria-selected')).toBe('false')
      expect(to.attributes('aria-selected')).toBe('true')
      expect(wrapper.findAll(activePanel)).toHaveLength(1)
    }
  })

  it.each(['token', 'per_request', 'image', 'video'] as const)('shows a single peak adjustment only when applicable to %s', async mode => {
    const g = group(1, [model('peak', mode)])
    const wrapper = render([{
      ...g, subscription_type: 'subscription', peak_rate_enabled: true, peak_rate_multiplier: 2,
      peak_start: '08:00', peak_end: '10:00'
    }])
    await wrapper.get('button[aria-label="查看 peak 的价格与资料"]').trigger('click')
    const text = wrapper.get('[data-plaza-offer]').text()
    expect(text.match(/08:00-10:00 ×2/g) ?? []).toHaveLength(mode === 'image' || mode === 'video' ? 0 : 1)
  })

  it('keeps prices accessible without performance links when V2 performance is disabled', async () => {
    const wrapper = render([group(1)])
    expect(wrapper.find('.group-link').exists()).toBe(false)
    await wrapper.get('button[aria-label="表格视图"]').trigger('click')
    expect(wrapper.find('.group-link').exists()).toBe(false)
    await wrapper.get('tbody button').trigger('click')
    expect(wrapper.get('[role=dialog]').text()).toContain('$4.00')
    expect(wrapper.find(statusTab).exists()).toBe(false)
    expect(wrapper.find('[data-plaza-performance]').exists()).toBe(false)
    expect(wrapper.find('[data-performance-panel]').exists()).toBe(false)
  })
})

describe('Model Plaza V2', () => {
  it('lists all groups first, without a nested scroll area, collapse control or rate filter', async () => {
    const wrapper = render(Array.from({ length: 12 }, (_, i) => group(i + 1)))
    const sidebar = wrapper.get('aside')
    const groups = sidebar.get('section')
    expect(sidebar.get('[data-filter]').attributes('data-filter')).toBe('group')
    expect(groups.get('h3').text()).toBe('分组')
    expect(groups.find('details, summary, [data-plaza-scroll], [role="scrollbar"]').exists()).toBe(false)
    expect(sidebar.find('[data-filter="rate"]').exists()).toBe(false)
    const buttons = groups.findAll('button[data-filter="group"]')
    expect(buttons).toHaveLength(13)
    expect(buttons[0].text()).toBe('全部')
    await buttons[12].trigger('click')
    expect(buttons[12].attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-model-card]').text()).toContain('Group 12')
    await buttons[0].trigger('click')
    expect(buttons[0].attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-model-card]').text()).toContain('Group 1')
  })

  it('shows the effective group rate once, including zero, independent of media prices and model counts', async () => {
    const offers = [
      { ...group(1, [model('img', 'image'), model('other')]), rate_multiplier: 0.65,
        image_rate_independent: true, image_rate_multiplier: 3 },
      { ...group(2, [model('vid', 'video')]), user_rate_multiplier: 0.25,
        video_rate_independent: true, video_rate_multiplier: 7 },
      { ...group(3), user_rate_multiplier: 0 }
    ]
    const wrapper = render(offers)
    const labels = () => wrapper.findAll('[data-filter="group"]').map(b => b.text())
    expect(labels()).toEqual(['全部', 'Group 3倍率0×', 'Group 2倍率0.25×', 'Group 1倍率0.65×'])
    expect(wrapper.get('[data-filter="platform"]').text()).toBe('全部4')
    expect(wrapper.get('[data-filter="billing"]').text()).toBe('全部4')
    await wrapper.setProps({ entries: buildCatalog([offers[0]]) })
    expect(labels()).toEqual(['全部', 'Group 1倍率0.65×'])
  })

  it('only brings a long result list back when it is completely above the visible area', async () => {
    const wrapper = render([group(1), group(2)])
    const results = wrapper.get<HTMLElement>('.scroll-mt-20').element
    const scroll = vi.fn()
    results.scrollIntoView = scroll
    const buttons = wrapper.findAll('[data-filter="group"]')
    results.getBoundingClientRect = () => new DOMRect(0, -500, 900, 1400)
    await buttons[1].trigger('click')
    expect(scroll).not.toHaveBeenCalled()
    results.getBoundingClientRect = () => new DOMRect(0, -1600, 900, 1400)
    await buttons[2].trigger('click')
    expect(scroll).toHaveBeenCalledWith({ block: 'start' })
  })

  it('fully expands all three filter lists and counts each model once per option', async () => {
    const models = [
      model('text'), model('image', 'image'), model('video', 'video'),
      model('call', 'per_request'), model('other', 'token', 'gemini')
    ]
    const wrapper = render([group(1, models), group(2, models)])
    const sidebar = wrapper.get('aside')
    expect(sidebar.findAll('h3').map(h => h.text())).toEqual(['分组', '平台', '计费方式'])
    expect(sidebar.find('details, summary, [data-plaza-scroll], [role="scrollbar"]').exists()).toBe(false)
    const platforms = sidebar.findAll('[data-filter="platform"]')
    const billing = sidebar.findAll('[data-filter="billing"]')
    expect(platforms.map(b => b.text())).toEqual(['全部5', 'OpenAI4', 'Gemini1'])
    expect(billing).toHaveLength(5)
    expect(billing[0].text()).toBe('全部5')
    expect(billing[1].text()).toContain('2')
    await platforms[2].trigger('click')
    expect(wrapper.findAll('[data-model-card]')).toHaveLength(1)
    expect(wrapper.get('[data-model-card]').text()).toContain('other')
    await platforms[0].trigger('click')
    await billing[4].trigger('click')
    expect(wrapper.findAll('[data-model-card]')).toHaveLength(1)
    expect(wrapper.get('[data-model-card]').text()).toContain('call')
  })

  it('keeps exact IDs and platforms separate, including in composite groups', () => {
    const entries = buildCatalog([group(1, [model(), model('DEMO'), model('demo', 'token', 'gemini')]), group(2)])
    expect(entries.map(e => [e.platform, e.name, e.offers.length])).toEqual([
      ['openai', 'demo', 2], ['openai', 'DEMO', 1], ['gemini', 'demo', 1]
    ])
  })

  it('resolves tier multipliers, personal discounts, wallet units, FX and zero cache cost', () => {
    const m = model()
    const tier = { min_tokens: 0, max_tokens: 100, input_price: null, output_price: null,
      cache_read_price: null, cache_write_price: null, per_request_price: null }
    m.pricing!.intervals = [tier, { ...tier, min_tokens: 100, max_tokens: null, input_multiplier: 2, output_price: 10e-6 }]
    const offer = { group: { ...group(2), user_rate_multiplier: 0.5 }, model: m }
    const display = {
      usdToCny: 7, settings: { ...defaultPlazaCurrencySettings(), wallet_unit_value: 0.5, customer_currency: 'CNY' as const }
    }
    const values = (index?: number) => summarizeOffer(offer, 1e6, display, index).map(p => p.lines.map(line => line.value))
    expect(values()).toEqual([['¥7.00'], ['¥14.00'], ['¥0.00'], []])
    expect(values(1)).toEqual([['¥14.00'], ['¥17.50'], ['¥0.00'], []])
  })

  it('switches context tiers and shows individual OpenAI cache writes in cards and table columns', async () => {
    const m = model()
    const tier = { min_tokens: 0, max_tokens: 100, input_price: null, output_price: null,
      cache_read_price: null, cache_write_price: null, per_request_price: null }
    m.pricing!.cache_write_price = 5e-6
    m.pricing!.cache_write_1h_price = 8e-6
    m.pricing!.cache_write_12h_price = 11e-6
    m.pricing!.intervals = [{ ...tier, min_tokens: 100, max_tokens: null,
      input_multiplier: 2, cache_write_multiplier: 2, cache_write_12h_price: 18e-6 }, tier]
    const media = model('media', 'video')
    media.time_pricing = { timezone: 'UTC', periods: [{ start_time: '01:00', end_time: '04:00', multiplier: 2 }] }
    const wrapper = render([group(1, [m, model('missing'), media])])
    const labels = ['输入', '输出', '读取缓存', '写入缓存']
    const first = ['$4.00', '$8.00', '$0.00', '$5.00（30分钟）$11.00（12小时）']
    const second = ['$8.00', '$8.00', '$0.00', '$10.00（30分钟）$18.00（12小时）']
    const cards = wrapper.findAll('[data-model-card]')
    const cardPrices = () => cards[0].findAll('dl dd').map(cell => compact(cell.text()))
    expect(cards[0].findAll('dl dt').map(cell => cell.text())).toEqual(labels)
    expect(cardPrices()).toEqual(first)
    expect(cards[1].findAll('dd').at(-1)!.text()).toBe('—')
    expect(cards[2].text()).not.toContain('01:00')
    await cards[0].get('select[data-context-tier]').setValue('1')
    expect(cardPrices()).toEqual(second)

    await wrapper.get('button[aria-label="表格视图"]').trigger('click')
    const headers = wrapper.findAll('thead th').map(cell => cell.text())
    const input = headers.indexOf('输入')
    expect(headers.slice(input, input + 4)).toEqual(labels)
    const rows = wrapper.findAll('tbody tr')
    const tablePrices = () => rows[0].findAll('td').slice(input, input + 4).map(cell => compact(cell.text()))
    expect(tablePrices()).toEqual(second)
    await rows[0].get('select[data-context-tier]').setValue('0')
    expect(tablePrices()).toEqual(first)
    await rows[0].get('select[data-context-tier]').setValue('1')
    expect(tablePrices()).toEqual(second)
    expect(rows[1].findAll('td')[input + 3].text()).toBe('—')
    expect(compact(rows[2].get('td[colspan="4"]').text())).toContain('$0.30/秒')
    expect(wrapper.get('tbody').text()).not.toContain('01:00')
  })

  it('shows one selected period per card and every period in the table', async () => {
    const m = model('demo', 'token', 'anthropic')
    m.pricing!.cache_write_price = 5e-6
    m.pricing!.cache_write_1h_price = 8e-6
    m.time_pricing = { timezone: 'Asia/Shanghai', periods: [
      { start_time: '00:00:00', end_time: '08:00:00', multiplier: 0.5 },
      { start_time: '18:00', end_time: '22:00', multiplier: 1.5 }
    ] }
    const wrapper = render([group(2, [m])])
    const card = wrapper.get('[data-model-card]')
    const period = card.get('select[data-period]')
    const labels = ['标准时段', '（00:00 至 08:00）', '（18:00 至 22:00）']
    const prices = [
      ['$8.00', '$16.00', '$0.00', '$10.00（5分钟）$16.00（1小时）'],
      ['$4.00', '$8.00', '$0.00', '$5.00（5分钟）$8.00（1小时）'],
      ['$12.00', '$24.00', '$0.00', '$15.00（5分钟）$24.00（1小时）']
    ]
    expect(period.findAll('option').map(option => option.text())).toEqual(labels)
    const expectCard = (index: number) => {
      expect(card.findAll('dl.catalog-period')).toHaveLength(1)
      expect(card.findAll('dd').map(cell => compact(cell.text()))).toEqual(prices[index])
    }
    expectCard(0)
    for (const index of [1, 2, 0]) {
      await period.setValue(String(index))
      expectCard(index)
    }

    await wrapper.get('button[aria-label="表格视图"]').trigger('click')
    const rows = wrapper.findAll('tbody tr.catalog-period')
    expect(rows).toHaveLength(3)
    rows.forEach((row, index) => {
      expect(row.text()).toContain(labels[index])
      expect(compact(row.text())).toContain(prices[index][3])
    })
  })

  it('localizes the period selector and keeps its selection when changing context tiers', async () => {
    const m = model()
    m.pricing!.cache_write_price = 5e-6
    m.pricing!.cache_write_12h_price = 10e-6
    const tier = { min_tokens: 0, max_tokens: 100, input_price: null, output_price: null,
      cache_read_price: null, cache_write_price: null, per_request_price: null }
    m.pricing!.intervals = [tier, { ...tier, min_tokens: 100, max_tokens: null, cache_write_multiplier: 3 }]
    m.time_pricing = { timezone: 'UTC', periods: [
      { start_time: '00:00:30', end_time: '08:00:00', multiplier: 0.5 }
    ] }
    const card = render([group(1, [m])], 'en').get('[data-model-card]')
    const period = card.get('select[data-period]')
    expect(period.findAll('option').map(option => option.text())).toEqual(['Standard hours', '(00:00:30 to 08:00)'])
    const writes = () => compact(card.findAll('dd').at(-1)!.text())
    expect(writes()).toBe('$5.00(30min)$10.00(12hr)')
    await period.setValue('1')
    expect(writes()).toBe('$2.50(30min)$5.00(12hr)')
    await card.get('select[data-context-tier]').setValue('1')
    expect(writes()).toBe('$7.50(30min)$15.00(12hr)')
    await period.setValue('0')
    expect(writes()).toBe('$15.00(30min)$30.00(12hr)')
    expect(card.text()).not.toContain('modelPlaza.')
  })

  it('includes only platform-specific writes even with no base cache write price', () => {
    const m = model()
    m.pricing!.cache_write_1h_price = 0
    m.pricing!.cache_write_12h_price = 2.5e-6
    const write = () => summarizeOffer({ group: group(2), model: m }, 1e6).at(-1)
    expect(write()?.lines).toEqual([{ value: '$5.00', qualifier: '12h' }])
    m.platform = 'anthropic'
    expect(write()?.lines).toEqual([{ value: '$0.00', qualifier: '1h' }])
  })

  it.each([
    ['video', 'perUnitSecond', '480p', '1080p', '$0.40', '$0.80'],
    ['image', 'perUnitImage', '1K', '4K', '$0.60', '$1.20'],
    ['per_request', 'perUnitRequest', 'SD', 'HD', '$0.10', '$0.20']
  ] as const)('shows each %s tier with its label instead of a stale flat price', (mode, unit, low, high, first, second) => {
    const m = model('media', mode)
    m.pricing!.intervals = [0.2, 0.4].map((price, i) => ({
      min_tokens: 0, max_tokens: null, input_price: null, output_price: null, tier_label: i ? high : low,
      cache_read_price: null, cache_write_price: null, per_request_price: price
    }))
    const offer = { model: m, group: { ...group(4), user_rate_multiplier: 0.5,
      image_rate_independent: true, image_rate_multiplier: 3, video_rate_independent: true, video_rate_multiplier: 2 } }
    expect(summarizeOffer(offer, 1e3)[0]).toMatchObject({
      suffix: 'modelPlaza.table.' + unit,
      lines: [{ value: first, qualifier: low }, { value: second, qualifier: high }]
    })
  })

  it('chooses a priced group, keeps minimum charge unscaled and never makes missing prices free', () => {
    const empty = model()
    empty.pricing!.input_price = empty.pricing!.output_price = empty.pricing!.cache_read_price = null
    const priced = model()
    priced.pricing!.image_minimum_charge = 0.25
    const wrapper = render([group(1, [empty]), group(2, [priced, { ...model('unpriced'), pricing: null }])])
    const cards = wrapper.findAll('[data-model-card]')
    expect(cards[0].text()).toContain('Group 2')
    expect(cards[0].text()).toContain('每张最低 $0.25')
    expect(cards[0].text()).toContain('$8.00')
    expect(cards[1].text()).toContain('未配置定价')
    expect(cards[1].text()).not.toContain('$0.00')
  })

  it('only compares offers matching all criteria and clears stale details when access changes', async () => {
    const wrapper = render([group(1), group(2, [model('demo', 'video'), model('another')])])
    const filter = (key: string, label: string) => wrapper.findAll('button[data-filter="' + key + '"]')
      .find(b => b.text().includes(label))!.trigger('click')
    await filter('billing', '按秒')
    expect(wrapper.findAll('[data-model-card]')).toHaveLength(1)
    expect(wrapper.get('[data-model-card]').text()).toContain('$0.60')
    await filter('group', 'Group 1')
    expect(wrapper.text()).toContain('没有匹配的模型')
    await filter('group', '全部')
    await wrapper.get('[data-model-card] button[aria-label^="查看"]').trigger('click')
    const offers = wrapper.findAll('[role=dialog] [data-plaza-offer]')
    expect(offers).toHaveLength(1)
    expect(offers[0].text()).toContain('Group 2')
    expect(offers[0].text()).toContain('$0.60')
    await wrapper.setProps({ entries: buildCatalog([group(1)]) })
    expect(wrapper.find('[role=dialog]').exists()).toBe(false)
  })

  it('shows one unscaled default, applies each group or personal rate once, and labels missing defaults', async () => {
    const m = model()
    const baseline = { ...m.pricing!, input_price: 8e-6, output_price: 24e-6 }
    const first = { ...m, default_pricing: baseline, pricing: { ...m.pricing!, input_price: 4e-6, output_price: 12e-6 } }
    const second = { ...m, default_pricing: baseline, pricing: { ...m.pricing!, input_price: 6e-6, output_price: 14e-6 } }
    const wrapper = render([
      { ...group(1, [first, model('missing')]), rate_multiplier: 0.5 },
      { ...group(2, [second]), rate_multiplier: 2, user_rate_multiplier: 0.25 }
    ])
    await wrapper.get('button[aria-label="查看 demo 的价格与资料"]').trigger('click')
    await flushPromises()
    const dialog = wrapper.get('[role=dialog]')
    expect(dialog.findAll('[data-plaza-default]')).toHaveLength(1)
    const defaults = dialog.get('[data-plaza-default]').text()
    expect(defaults).toContain('$8.00')
    expect(defaults).toContain('$24.00')
    const offers = dialog.findAll('[data-plaza-offer]')
    expect(offers).toHaveLength(2)
    for (const [name, input, output] of [['Group 1', '$2.00', '$6.00'], ['Group 2', '$1.50', '$3.50']]) {
      const row = offers.find(offer => offer.text().includes(name))!
      expect(row.element.firstElementChild?.textContent).toContain(name)
      expect(row.element.firstElementChild?.textContent).not.toContain('demo')
      expect(row.text()).toContain(input)
      expect(row.text()).toContain(output)
    }
    expect(dialog.find('.plaza-pricing-table').exists()).toBe(false)
    await dialog.get('button[aria-label="Close modal"]').trigger('click')
    await wrapper.get('button[aria-label="查看 missing 的价格与资料"]').trigger('click')
    await flushPromises()
    const missing = wrapper.get('[role=dialog] [data-plaza-default]').text()
    expect(missing).toContain(zh.modelPlaza.catalog.defaultUnavailable)
    expect(missing).not.toContain('$8.00')
    expect(wrapper.get('[role=dialog] [data-plaza-offer]').text()).toContain('$2.00')
  })

  it.each([
    ['1M', '¥35.00', '¥14.00', '¥7.00'],
    ['1K', '¥0.035', '¥0.014', '¥0.007']
  ])('displays image-only token rates in %s with personal and time adjustments but an unscaled default', async (unit, base, standard, offPeak) => {
    const m = model()
    m.pricing = {
      ...m.pricing!, input_price: null, output_price: null, cache_read_price: null,
      image_input_price: 0, image_output_price: 8e-6
    }
    m.default_pricing = { ...m.pricing, image_input_price: null, image_output_price: 10e-6 }
    m.time_pricing = { timezone: 'Asia/Shanghai', periods: [
      { start_time: '00:00', end_time: '08:00', multiplier: 0.5 }
    ] }
    const wrapper = render([{
      ...group(2, [m]), user_rate_multiplier: 0.5, image_rate_independent: true, image_rate_multiplier: 3
    }])
    await wrapper.setProps({ priceDisplay: {
      usdToCny: 7, settings: { ...defaultPlazaCurrencySettings(), wallet_unit_value: 0.5, customer_currency: 'CNY' }
    } })
    await wrapper.findAll('button').find(b => b.text() === unit)!.trigger('click')
    await wrapper.get('button[aria-label="查看 demo 的价格与资料"]').trigger('click')
    const dialog = wrapper.get('[role=dialog]')
    expect(dialog.text()).not.toContain(zh.modelPlaza.catalog.defaultUnavailable)
    expect(dialog.text()).not.toContain(zh.modelPlaza.detail.noPricing)
    const defaults = dialog.get('[data-plaza-default]')
    expect(defaults.findAll('dt').map(cell => cell.text())).toEqual(['图片输出 Token'])
    expect(defaults.get('dd').text()).toBe(base)
    const offer = dialog.get('[data-plaza-offer]')
    expect(offer.findAll('dt').map(cell => cell.text())).toEqual([
      '图片输入 Token', '图片输出 Token', '图片输入 Token', '图片输出 Token'
    ])
    expect(offer.findAll('dd').map(cell => cell.text())).toEqual(['¥0.00', standard, '¥0.00', offPeak])
  })

  it('keeps mixed token rates separate from per-image and per-second charges', async () => {
    const mixed = model()
    mixed.pricing!.image_output_price = 16e-6
    const perImage = model('demo', 'image')
    const perSecond = model('demo', 'video')
    for (const media of [perImage, perSecond]) media.pricing!.image_output_price = 99e-6
    const wrapper = render([group(1, [mixed]), group(2, [perImage]), group(3, [perSecond])], 'en')
    await wrapper.get('[data-model-card] button[aria-label^="View"]').trigger('click')
    const [text, image, video] = wrapper.findAll('[data-plaza-offer]')
    expect(text.text()).toContain('$4.00')
    expect(text.text()).toContain('Image output tokens')
    expect(text.text()).toContain('$16.00')
    expect(image.get('dd').text()).toContain('$0.60')
    expect(video.get('dd').text()).toContain('$0.90')
    for (const row of [image, video]) expect(row.findAll('dd')).toHaveLength(1)
  })

  it('does not substitute official data for the site default or group prices', async () => {
    const m = model()
    m.official_pricing = { input_price: 123e-6, output_price: 456e-6, cache_write_price: null, cache_read_price: null }
    const wrapper = render([group(1, [m])])
    await wrapper.get('[data-model-card] button[aria-label^="查看"]').trigger('click')
    expect(wrapper.get('[role=dialog]').text()).toContain('$4.00')
    expect(wrapper.get('[role=dialog] [data-plaza-default]').text()).toContain(zh.modelPlaza.catalog.defaultUnavailable)
    const offer = wrapper.get('[role=dialog] [data-plaza-offer]')
    expect(offer.text()).toContain('Group 1')
    expect(offer.text()).not.toContain('$123.00')
    expect(wrapper.find('[data-base-price-multipliers]').exists()).toBe(false)
    const original = wrapper.get('[role=dialog] [data-plaza-official]')
    expect(original.text()).toContain(zh.modelPlaza.catalog.officialNative)
    expect(original.text()).toContain('$123.00')
  })

  it('supports English, copy, search, both layouts and matching 1K prices in details', async () => {
    const wrapper = render([group(1), group(2)], 'en')
    await wrapper.get('button[aria-label="Copy model ID demo"]').trigger('click')
    expect(copy).toHaveBeenCalledWith('demo')
    await wrapper.findAll('button').find(b => b.text() === '1K')!.trigger('click')
    await wrapper.get('button[aria-label="Table view"]').trigger('click')
    expect(wrapper.get('tbody').text()).toContain('$0.004')
    await wrapper.get('tbody button').trigger('click')
    expect(wrapper.findAll('[role=dialog] [data-plaza-offer]')).toHaveLength(2)
    expect(wrapper.get('[role=dialog]').text()).toContain('$0.008')
    expect(wrapper.get('[role=dialog]').text()).toContain('Per 1K tokens')
    await wrapper.setProps({ search: '  group 2 ' })
    expect(wrapper.get('tbody').text()).not.toContain('Group 1')
    expect(wrapper.get('tbody').text()).toContain('$0.008')
    expect(wrapper.text()).not.toContain('modelPlaza.')
  })

  it.each(['grid', 'table'])('paginates 21 distinct models in %s and resets on search', async layout => {
    const models = Array.from({ length: 43 }, (_, i) => model('m-' + i))
    const wrapper = render([group(1, models), group(2, models)])
    if (layout === 'table') await wrapper.get('button[aria-label="表格视图"]').trigger('click')
    const items = () => wrapper.findAll(layout === 'table' ? 'tbody tr' : '[data-model-card]')
    expect(wrapper.getComponent(Pagination).props('pageSize')).toBe(21)
    expect(items()).toHaveLength(21)
    expect(items()[20].text()).toContain('m-20')
    wrapper.get('.scroll-mt-20').element.scrollIntoView = vi.fn()
    wrapper.getComponent(Pagination).vm.$emit('update:page', 2)
    await wrapper.vm.$nextTick()
    expect(items()).toHaveLength(21)
    expect(items()[0].text()).toContain('m-21')
    wrapper.getComponent(Pagination).vm.$emit('update:page', 3)
    await wrapper.vm.$nextTick()
    expect(items()).toHaveLength(1)
    expect(items()[0].text()).toContain('m-42')
    await wrapper.setProps({ search: 'm-0' })
    expect(items()[0].text()).toContain('m-0')
    expect(wrapper.findComponent(Pagination).exists()).toBe(false)
  })

  it('hides pagination at exactly 21 models and returns to page one when filtering', async () => {
    const models = Array.from({ length: 21 }, (_, i) => model('a-' + i))
    const wrapper = render([group(1, models), group(2, [model('b')])])
    wrapper.get('.scroll-mt-20').element.scrollIntoView = vi.fn()
    wrapper.getComponent(Pagination).vm.$emit('update:page', 2)
    await wrapper.vm.$nextTick()
    expect(wrapper.findAll('[data-model-card]')).toHaveLength(1)
    await wrapper.findAll('[data-filter="group"]')[1].trigger('click')
    expect(wrapper.findAll('[data-model-card]')).toHaveLength(21)
    expect(wrapper.findComponent(Pagination).exists()).toBe(false)
  })
})
