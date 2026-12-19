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
import PlazaGroupSection from '../PlazaGroupSection.vue'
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
    stubs: { teleport: true, Icon: true, PlatformIcon: true, GroupBadge: true, PlazaFilterBar: true }
  }
}

function render(groups: ModelPlazaGroup[], locale = 'zh') {
  return mount(PlazaCatalog, {
    props: { entries: buildCatalog(groups), search: '' },
    global: plazaGlobal(locale)
  })
}

const compact = (text: string) => text.replace(/\s+/g, '')

describe('Model Plaza group performance', () => {
  it('keeps V1 unchanged even if a stale response advertises performance', async () => {
    const response = { description: '', groups: [group(7, [model('first'), model('second')])] }
    const wrapper = mount(ModelPlazaContent, {
      props: { mode: 'v1', loading: false, response },
      global: plazaGlobal()
    })
    expect(wrapper.find('[data-plaza-performance]').exists()).toBe(false)
    await wrapper.setProps({ response: { ...response, performance_enabled: true } })
    expect(wrapper.find('[data-plaza-performance], [data-performance-panel], .group-link').exists()).toBe(false)
    expect(wrapper.findAll('[data-model-name]')).toHaveLength(2)
  })

  it.each(['grid', 'table'])('opens the displayed V2 group and exact model from the %s', async layout => {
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
    const sections = wrapper.findAllComponents(PlazaGroupSection)
    expect(sections.map(section => section.props('group').id)).toEqual([22, 11])
    expect(sections.map(section => section.get('[data-plaza-performance]').attributes('aria-expanded'))).toEqual(['true', 'true'])
    expect(wrapper.findAll('[data-performance-panel]')).toHaveLength(2)
    expect(wrapper.getComponent({ name: 'PerformanceStub' }).props()).toMatchObject({
      groupId: 22, model: { name: 'Demo-X', platform: 'gemini' }
    })
    expect(sections[1].getComponent({ name: 'PerformanceStub' }).props()).toMatchObject({
      groupId: 11, model: { name: 'Demo-X', platform: 'gemini' }
    })
    await wrapper.setProps({ response: { description: '', groups, performance_enabled: false } })
    expect(wrapper.find('.group-link, [data-plaza-performance], [data-performance-panel]').exists()).toBe(false)
  })

  it('expands all groups from the price comparison and allows independent collapse', async () => {
    const wrapper = render([group(1), group(2)])
    await wrapper.setProps({ performanceEnabled: true })
    expect(wrapper.find('[data-performance-panel]').exists()).toBe(false)
    await wrapper.get('button[aria-label="查看 demo 的分组价格"]').trigger('click')
    await flushPromises()
    const sections = wrapper.findAllComponents(PlazaGroupSection)
    expect(wrapper.findAll('[data-performance-panel]')).toHaveLength(2)
    const toggle = sections[1].get('[data-plaza-performance]')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(sections[0].find('[data-performance-panel]').exists()).toBe(true)
    expect(sections[1].find('[data-performance-panel]').exists()).toBe(false)
    await toggle.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-performance-panel]')).toHaveLength(2)
  })

  it('keeps prices accessible without performance links when V2 performance is disabled', async () => {
    const wrapper = render([group(1)])
    expect(wrapper.find('.group-link').exists()).toBe(false)
    await wrapper.get('button[aria-label="表格视图"]').trigger('click')
    expect(wrapper.find('.group-link').exists()).toBe(false)
    await wrapper.get('tbody button').trigger('click')
    expect(wrapper.get('[role=dialog]').text()).toContain('$4.00')
    expect(wrapper.find('[data-plaza-performance]').exists()).toBe(false)
    expect(wrapper.find('[data-performance-panel]').exists()).toBe(false)
  })
})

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
