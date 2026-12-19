import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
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
import PlazaCatalog from '../PlazaCatalog.vue'
import PlazaGroupSection from '../PlazaGroupSection.vue'
import { buildCatalog, summarizeOffer } from '../plazaCatalog'

enableAutoUnmount(afterEach)
vi.mock('@vueuse/core', async importOriginal => {
  const { ref } = await import('vue')
  return { ...await importOriginal<typeof import('@vueuse/core')>(), useMediaQuery: () => ref(true) }
})
const copy = vi.hoisted(() => vi.fn())
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: copy }) }))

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

function render(groups: ModelPlazaGroup[], locale = 'zh') {
  return mount(PlazaCatalog, {
    props: { entries: buildCatalog(groups), search: '' },
    global: {
      plugins: [createPinia(), createI18n({ legacy: false, locale, messages: {
        zh: { ...zhCore, ...zh }, en: { ...enCore, ...en }
      } })],
      stubs: { teleport: true, Icon: true, PlatformIcon: true, GroupBadge: true }
    }
  })
}

describe('Model Plaza V2', () => {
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
    const values = summarizeOffer({ group: { ...group(2), user_rate_multiplier: 0.5 }, model: m }, 1e6,
      { usdToCny: 7, settings: { ...defaultPlazaCurrencySettings(), wallet_unit_value: 0.5, customer_currency: 'CNY' } })
    expect(values.map(p => p.value)).toEqual(['¥7.00–¥14.00', '¥14.00–¥17.50', '¥0.00', null])
  })

  it('separates cache reads from the full write range in both cards and table columns', async () => {
    const m = model()
    const tier = { min_tokens: 0, max_tokens: 100, input_price: null, output_price: null,
      cache_read_price: null, cache_write_price: null, per_request_price: null }
    m.pricing!.cache_write_price = 5e-6
    m.pricing!.cache_write_1h_price = 8e-6
    m.pricing!.intervals = [tier, { ...tier, min_tokens: 100, max_tokens: null, cache_write_12h_price: 18e-6 }]
    const wrapper = render([group(1, [m, model('missing'), model('media', 'video')])])
    const labels = ['输入', '输出', '读取缓存', '写入缓存']
    const values = ['$4.00', '$8.00', '$0.00', '$5.00–$18.00']
    const cards = wrapper.findAll('[data-model-card]')
    expect(cards[0].get('dl').classes()).toContain('grid-cols-2')
    expect(cards[0].findAll('dt').map(cell => cell.text())).toEqual(labels)
    expect(cards[0].findAll('dd').map(cell => cell.text())).toEqual(values)
    expect(cards[1].findAll('dd').at(-1)!.text()).toBe('—')

    await wrapper.get('button[aria-label="表格视图"]').trigger('click')
    expect(wrapper.findAll('thead th').slice(3, 7).map(cell => cell.text())).toEqual(labels)
    const rows = wrapper.findAll('tbody tr')
    expect(rows[0].findAll('td').slice(3, 7).map(cell => cell.text())).toEqual(values)
    expect(rows[1].findAll('td')[6].text()).toBe('—')
    expect(rows[2].get('td[colspan="4"]').text()).toContain('/ 秒')
  })

  it('includes duration-specific writes even with no base cache write price', () => {
    const m = model()
    m.pricing!.cache_write_1h_price = 0
    m.pricing!.cache_write_12h_price = 2.5e-6
    const write = () => summarizeOffer({ group: group(2), model: m }, 1e6).at(-1)
    expect(write()).toMatchObject({ label: 'modelPlaza.catalog.cacheWrite', value: '$5.00' })
    m.platform = 'anthropic'
    expect(write()).toMatchObject({ label: 'modelPlaza.catalog.cacheWrite', value: '$0.00' })
  })

  it.each([
    ['video', 'perUnitSecond', '$0.40–$0.80'],
    ['image', 'perUnitImage', '$0.60–$1.20'],
    ['per_request', 'perUnitRequest', '$0.10–$0.20']
  ] as const)('uses the configured %s tiers instead of a stale flat price', (mode, unit, amount) => {
    const m = model('media', mode)
    m.pricing!.intervals = [0.2, 0.4].map(price => ({
      min_tokens: 0, max_tokens: null, input_price: null, output_price: null,
      cache_read_price: null, cache_write_price: null, per_request_price: price
    }))
    const offer = { model: m, group: { ...group(4), user_rate_multiplier: 0.5,
      image_rate_independent: true, image_rate_multiplier: 3, video_rate_independent: true, video_rate_multiplier: 2 } }
    expect(summarizeOffer(offer, 1e3)[0]).toMatchObject({ suffix: 'modelPlaza.table.' + unit, value: amount })
  })

  it('chooses a priced group, keeps minimum charge unscaled and never makes missing prices free', () => {
    const empty = model()
    empty.pricing!.input_price = empty.pricing!.output_price = empty.pricing!.cache_read_price = null
    const priced = model()
    priced.pricing!.image_minimum_charge = 0.25
    const wrapper = render([group(1, [empty]), group(2, [priced, { ...model('unpriced'), pricing: null }])])
    const cards = wrapper.findAll('[data-model-card]')
    expect(cards[0].text()).toContain('Group 2')
    expect(cards[0].text()).toContain('单次最低 $0.25')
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
    expect(wrapper.findAllComponents(PlazaGroupSection)).toHaveLength(1)
    expect(wrapper.getComponent(PlazaGroupSection).props('group').models).toEqual([model('demo', 'video')])
    await wrapper.setProps({ entries: buildCatalog([group(1)]) })
    expect(wrapper.find('[role=dialog]').exists()).toBe(false)
  })

  it('keeps only the site price, including when a cached response contains official data', async () => {
    const m = model()
    m.official_pricing = { input_price: 123e-6, output_price: 456e-6, cache_write_price: null, cache_read_price: null }
    const wrapper = render([group(1, [m])])
    await wrapper.get('[data-model-card] button[aria-label^="查看"]').trigger('click')
    expect(wrapper.get('[role=dialog]').text()).toContain('$4.00')
    expect(wrapper.findAll('[role=dialog] tbody td')).toHaveLength(6)
    expect(wrapper.find('[data-base-price-multipliers]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('官方')
    expect(wrapper.text()).not.toContain('$123.00')
  })

  it('supports English, copy, search, both layouts and matching 1K prices in details', async () => {
    const wrapper = render([group(1), group(2)], 'en')
    await wrapper.get('button[aria-label="Copy model ID demo"]').trigger('click')
    expect(copy).toHaveBeenCalledWith('demo')
    await wrapper.findAll('button').find(b => b.text() === '1K')!.trigger('click')
    await wrapper.get('button[aria-label="Table view"]').trigger('click')
    expect(wrapper.get('tbody').text()).toContain('$0.004')
    await wrapper.get('tbody button').trigger('click')
    expect(wrapper.findAllComponents(PlazaGroupSection)).toHaveLength(2)
    expect(wrapper.get('[role=dialog]').text()).toContain('$0.008')
    expect(wrapper.get('[role=dialog]').text()).toContain('Per 1K tokens')
    await wrapper.setProps({ search: '  group 2 ' })
    expect(wrapper.get('tbody').text()).not.toContain('Group 1')
    expect(wrapper.get('tbody').text()).toContain('$0.008')
    expect(wrapper.text()).not.toContain('modelPlaza.')
  })

  it('paginates model results and resets the page when searching', async () => {
    const wrapper = render([group(1, Array.from({ length: 25 }, (_, i) => model('m-' + i)))])
    expect(wrapper.findAll('[data-model-card]')).toHaveLength(24)
    wrapper.get('.scroll-mt-20').element.scrollIntoView = vi.fn()
    wrapper.getComponent(Pagination).vm.$emit('update:page', 2)
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-model-card]').text()).toContain('m-24')
    await wrapper.setProps({ search: 'm-0' })
    expect(wrapper.get('[data-model-card]').text()).toContain('m-0')
  })
})
