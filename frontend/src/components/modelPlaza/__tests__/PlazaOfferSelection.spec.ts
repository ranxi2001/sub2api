import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import { defaultPlazaCurrencySettings } from '@/utils/plazaCurrency'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import PlazaCatalog from '../PlazaCatalog.vue'
import { buildCatalog } from '../plazaCatalog'

enableAutoUnmount(afterEach)
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))
vi.mock('../PlazaPerformancePanel.vue', () => ({
  __esModule: true,
  default: { name: 'PerformanceStub', props: ['groupId'], template: '<div data-stats>{{ groupId }}</div>' }
}))

const stats = (tps: number) => ({
  success_rate: 99, avg_ttft_ms: 423, avg_latency_ms: 811, output_tokens_per_second: tps,
})

function image(name = 'gpt-image-2'): PlazaModel {
  return {
    name, platform: 'openai', official_pricing: null, stats: stats(16),
    pricing: {
      billing_mode: 'token', input_price: null, output_price: null, cache_read_price: null, cache_write_price: null,
      image_input_price: 0, image_output_price: 12e-6, per_request_price: null, intervals: []
    },
  }
}

function groups(model = image()): ModelPlazaGroup[] {
  const fixed = (billing_mode: 'image' | 'per_request', amount: number, tps: number) => ({
    ...model, stats: stats(tps), time_pricing: undefined, token_rates: undefined,
    pricing: { ...model.pricing!, billing_mode, per_request_price: amount },
  })
  return [model, fixed('image', 0.75, 31), fixed('per_request', 0.3, 54)].map((m, i) => ({
    id: 11 + i, name: ['Standard', 'Creative', 'Fast'][i], description: '', platform: 'openai',
    subscription_type: 'standard', rate_multiplier: [0.1, 0.2, 0.3][i],
    peak_rate_enabled: false, peak_start: '', peak_end: '', peak_rate_multiplier: 1,
    is_exclusive: false, image_rate_independent: false, image_rate_multiplier: 1,
    video_rate_independent: false, video_rate_multiplier: 1, long_context_pricing_enabled: true, models: [m]
  }))
}

function show(list: ModelPlazaGroup[], locale = 'zh') {
  return mount(PlazaCatalog, {
    props: {
      entries: buildCatalog(list), search: '', performanceEnabled: true, priceDisplay: {
        usdToCny: 7, settings: { ...defaultPlazaCurrencySettings(), customer_currency: 'CNY', wallet_currency: 'CNY' }
      }
    },
    global: {
      plugins: [createPinia(), createI18n({ legacy: false, locale, messages: { zh, en } })],
      stubs: { teleport: true, Icon: true, PlatformIcon: true, RouterLink: true }
    }
  })
}

const selector = 'select[data-offer-group]'
const card = '[data-model-card]'
const quote = '[data-token-extras]'
const priceLink = 'button[aria-label="查看 gpt-image-2 的价格与资料"]'
const current = (el: Element) => (el as HTMLSelectElement).value

describe('comparing prices for one model across groups', () => {
  it('includes image-only token prices before falling through to the next group and keeps zeros', async () => {
    const w = show(groups())
    const first = w.get(card)
    expect(first.text()).not.toContain('未配置定价')
    expect(first.get(quote).text()).toContain('图片输入 Token')
    expect(first.get(quote).text()).toContain('¥0.00')
    expect(first.get(quote).text()).toContain('¥1.20')
    expect(current(first.get(selector).element)).toBe('11')
    await w.findAll('button').find(b => b.text() === '1K')!.trigger('click')
    expect(first.get(quote).text()).toContain('¥0.0012')
    await w.get('button[aria-label="表格视图"]').trigger('click')
    expect(w.get('tbody ' + quote).text()).toContain('¥0.0012')
    expect(w.get('tbody td[colspan="4"]').text()).toContain('图片输出 Token')
  })

  it('switches quote, method and measured TPS together, and opens the chosen prices first', async () => {
    const w = show(groups())
    const first = w.get(card)
    await first.get(selector).setValue('12')
    expect(first.find(quote).exists()).toBe(false)
    expect(first.text()).toContain('¥0.15')
    expect(first.text()).not.toContain('¥1.20')
    expect(first.get('[data-measured-tps]').text()).toContain('31')
    await first.get(selector).setValue('13')
    expect(first.text()).toContain('¥0.09')
    expect(first.get('[data-measured-tps]').text()).toContain('54')
    await first.get(priceLink).trigger('click')
    expect(w.get('[data-plaza-tab="prices"]').attributes('aria-selected')).toBe('true')
    expect(w.get('[data-plaza-offer]').text()).toContain('Fast')
    expect(w.get('[data-plaza-offer]').text()).toContain('¥0.09')
    expect(w.findAll('[data-plaza-offer]')).toHaveLength(3)
    expect(w.get('[data-plaza-offer][aria-current=true]').text()).toContain('Fast')
    expect(w.get('[data-plaza-default]').text()).not.toContain('每 1M Token')
    const methods = w.findAll('[data-plaza-offer] [data-offer-unit]').map(el => el.text())
    expect(methods).toEqual(['按次计费', '每 1M Token', '按图片计费'])
  })

  it('reuses the selection in the table and sends the performance shortcut to the selected group', async () => {
    const w = show(groups())
    await w.get(selector).setValue('13')
    await w.get('button[aria-label="表格视图"]').trigger('click')
    expect(current(w.get('tbody ' + selector).element)).toBe('13')
    await w.get('tbody ' + selector).setValue('12')
    expect(w.get('tbody').text()).toContain('¥0.15')
    await w.get('tbody .group-link').trigger('click')
    await flushPromises()
    expect(w.get('[data-plaza-tab="status"]').attributes('aria-selected')).toBe('true')
    expect(w.get('[data-stats]').text()).toBe('12')
  })

  it('does not leak an earlier selection into another model or quote a filtered-out group', async () => {
    const list = groups()
    list[0].models.push(image('second'))
    list[1].models.push(image('second'))
    const w = show(list)
    await w.get(selector).setValue('13')
    expect(w.findAll(selector).map(el => current(el.element))).toEqual(['13','11'])
    await w.setProps({ search: 'Creative' })
    expect(w.find(selector).exists()).toBe(false)
    expect(w.get(card).text()).toContain('¥0.15')
    expect(w.get(card).text()).not.toContain('Fast')
    await w.setProps({ search: '', entries: buildCatalog(list.slice(0, 2)) })
    expect(current(w.get(selector).element)).toBe('11')
  })

  it('retains the chosen period for each group and separates generated-image rates from ordinary tokens', async () => {
    const m = image()
    m.time_pricing = { timezone: 'UTC', periods: [{ start_time: '01:00', end_time: '03:00', multiplier: 0.5 }] }
    const list = groups(m)
    Object.assign(list[0], { image_rate_independent:true, image_rate_multiplier: 0.8, user_rate_multiplier:0.25 })
    const w = show(list)
    await w.get('select[data-period]').setValue('1')
    expect(w.get(quote).text()).toContain('¥1.50')
    expect(w.get('[data-generated-rate]').text()).toContain('¥4.80')
    await w.get(selector).setValue('12')
    expect(w.find('[data-generated-rate]').exists()).toBe(false)
    expect(w.find('select[data-period]').exists()).toBe(false)
    await w.get(selector).setValue('11')
    expect(w.get(quote).text()).toContain('¥1.50')
    await w.get(priceLink).trigger('click')
    expect(w.get('[data-plaza-offer]').findAll('[data-generated-rate]').map(el=>el.text()).join(' ')).toContain('¥4.80')
  })

  it('uses the same currency for English audio-only and mixed token cards and their table', async () => {
    const m = image('audio')
    m.pricing!.image_input_price = m.pricing!.image_output_price = null
    m.token_rates = { audio_input: 10e-6, audio_cached: 0, audio_output: 20e-6, storage_per_hour: 1e-6 }
    const list = groups(m).slice(0,1)
    const w = show(list, 'en')
    expect(w.find(selector).exists()).toBe(false)
    expect(w.get(quote).text()).toContain('Audio input')
    expect(w.get(quote).text()).toContain('¥1.00')
    expect(w.get(quote).text()).toContain('¥0.00')
    expect(w.get(quote).text()).toContain('¥0.10')
    m.pricing!.input_price = 5e-6
    await w.setProps({ entries: buildCatalog(list) })
    expect(w.get(card).text()).toContain('¥0.50')
    await w.get('button[aria-label="Table view"]').trigger('click')
    expect(w.get('tbody').text()).toContain('¥0.50')
    expect(w.get('tbody ' + quote).text()).toContain('¥2.00')
  })

  it('does not repeat independent media prices for every text tier in the same period', async () => {
    const m = image()
    m.pricing!.input_price = 4e-6
    m.pricing!.intervals = [0, 1000].map(min_tokens => ({
      min_tokens, max_tokens: min_tokens === 0 ? 1000 : null, input_price: min_tokens === 0 ? 4e-6 : 8e-6,
      output_price: null, cache_read_price: null, cache_write_price: null, per_request_price: null
    }))
    m.time_pricing = { timezone: 'UTC', periods: [{ start_time: '01:00', end_time: '03:00', multiplier: 0.5 }] }
    const w = show(groups(m))
    await w.get('select[data-context-tier]').setValue('1')
    await w.get(selector).setValue('12')
    expect(w.find('select[data-context-tier]').exists()).toBe(false)
    await w.get(selector).setValue('11')
    expect(w.get(card).text()).toContain('¥0.80')
    await w.get(priceLink).trigger('click')
    const offer = w.get('[data-plaza-offer]')
    expect(offer.findAll(quote)).toHaveLength(2)
    expect(offer.findAll(quote).map(el=>el.text()).join(' ')).toContain('¥0.60')
  })

  it('keeps an explicitly selected unpriced offer and never borrows the statistics of a priced one', async () => {
    const list = groups()
    list[1].models[0].pricing = null
    const w = show(list)
    await w.get(selector).setValue('12')
    expect(w.get(card).text()).toContain('未配置定价')
    expect(w.get(card).find(quote).exists()).toBe(false)
    await w.get(priceLink).trigger('click')
    const dialog = w.get('[role=dialog]')
    expect(dialog.get('[data-measured-tps]').text()).toContain('31')
    expect(dialog.get('[data-plaza-offer]').text()).toContain('Creative')
    expect(dialog.get('[data-plaza-offer]').text()).toContain('未配置定价')
  })

  it.each([['zh','每张最低 ¥0.25'],['en','Minimum ¥0.25 per image']])('keeps the final per-image minimum unscaled in %s', async (locale, label) => {
    const m = image()
    m.pricing!.image_minimum_charge = 0.25
    const w = show(groups(m), locale)
    expect(w.get(card).text()).toContain(label)
    await w.get(card + ' footer button').trigger('click')
    expect(w.get('[data-plaza-offer]').text()).toContain(label)
    expect(w.findAll('[data-plaza-offer]')[1].text()).not.toContain(label)
  })
})
