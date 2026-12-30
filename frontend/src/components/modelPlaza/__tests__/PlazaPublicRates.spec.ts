import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import type { ModelPlazaGroup, PlazaExpressionPricing, PlazaModel } from '@/api/modelPlaza'
import en from '@/i18n/locales/en/dashboard'
import zh from '@/i18n/locales/zh/dashboard'
import { defaultPlazaCurrencySettings } from '@/utils/plazaCurrency'
import PlazaCatalogResults from '../PlazaCatalogResults.vue'
import PlazaPriceComparison from '../PlazaPriceComparison.vue'
import PlazaModelPricingTable from '../PlazaModelPricingTable.vue'
import { buildCatalog } from '../plazaCatalog'

const priceDisplay = {
  usdToCny: 7,
  settings: { ...defaultPlazaCurrencySettings(), wallet_currency: 'CNY' as const, customer_currency: 'CNY' as const }
}
const model: PlazaModel = {
  name: 'demo', platform: 'deepseek',
  pricing: {
    billing_mode: 'token', input_price: 1.5e-6, output_price: 4e-6, cache_read_price: 0, cache_write_price: null,
    image_input_price: null, image_output_price: null, per_request_price: null, intervals: []
  },
  official_pricing: {
    currency: 'CNY', input_price: 2e-6, output_price: 8e-6, cache_read_price: null, cache_write_price: null
  }
}
const group: ModelPlazaGroup = {
  id: 1, name: 'Demo group', description: '', platform: 'deepseek', subscription_type: 'standard', rate_multiplier: 0.5,
  peak_rate_enabled: false, peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: false,
  image_rate_independent: false, image_rate_multiplier: 1, video_rate_independent: false, video_rate_multiplier: 1,
  long_context_pricing_enabled: true, models: [model]
}
const global = (locale = 'en') => ({
  plugins: [createPinia(), createI18n({ legacy: false, locale, messages: { en, zh } })]
})

const settlement = {
  ...priceDisplay,
  settings: { ...priceDisplay.settings, wallet_unit_value: 0.25, customer_currency: 'USD' as const },
  settlement: { currency: 'CNY' as const, usd_to_cny_rate: 7 }
}

const expression: PlazaExpressionPricing = {
  observed_at: '2026-12-30T08:00:00Z',
  tiers: [
    {
      name: 'Night', active: true,
      when: [{ any: [
        { kind: 'clock', metric: 'minute_of_day', timezone: 'Asia/Shanghai', operator: '>=', value: 1380 },
        { kind: 'clock', metric: 'minute_of_day', timezone: 'Asia/Shanghai', operator: '<', value: 480 }
      ] }],
      prices: { input: 7e-6, output: 14e-6 }, fixed_fee: 0.06
    },
    { name: 'Long', when: [{ kind: 'context', metric: 'ctx', operator: '>', value: 128000 }], prices: { input: 28e-6 } },
    { name: 'Free', prices: {} }
  ]
}

describe('public rate labels and reference prices', () => {
  it.each([
    ['grid', 'zh', 'CNY', '¥2.00'],
    ['table', 'en', 'USD', '$2.00']
  ] as const)('keeps the official currency independent of the customer quote in %s', (view, locale, currency, amount) => {
    const featured = { ...model, official_pricing: { ...model.official_pricing!, currency } }
    const wrapper = mount(PlazaCatalogResults, { props: {
      entries: buildCatalog([{ ...group, models: [featured] }]), view, unit: '1M', priceDisplay
    }, global: global(locale) })
    expect(wrapper.text()).toContain('¥0.75')
    const official = wrapper.get('[data-plaza-official]')
    expect(official.text()).toContain(currency)
    expect(official.text()).toContain(amount)
    expect(official.text()).not.toContain('¥0.75')
  })

  it('shows original reference tiers and independent group rates together', () => {
    const withTiers: PlazaModel = { ...model, official_pricing: {
      ...model.official_pricing!,
      intervals: [
        { min_tokens: 0, max_tokens: 128000, input_price: 2e-6, output_price: 8e-6, cache_read_price: null, cache_write_price: null, per_request_price: null },
        { min_tokens: 128000, max_tokens: null, input_price: 0, output_price: 10e-6, cache_read_price: null, cache_write_price: null, per_request_price: null }
      ]
    } }
    const wrapper = mount(PlazaPriceComparison, { props: {
      offers: [{ group, model: withTiers }], tokenUnit: '1M', priceDisplay
    }, global: global() })
    const official = wrapper.get('[data-plaza-official]')
    for (const text of ['128K', 'CNY', '¥2.00', '¥0.00', '¥10.00']) expect(official.text()).toContain(text)
    expect(wrapper.get('[data-plaza-offer]').text()).toContain('¥0.75')
  })

  it('changes list quotes between expression tiers while preserving clock scope and zero', async () => {
    const ruleModel: PlazaModel = { ...model, tariff_mode: 'expression', expression_pricing: expression }
    const wrapper = mount(PlazaCatalogResults, { props: {
      entries: buildCatalog([{ ...group, models: [ruleModel] }]), view: 'grid', unit: '1M', priceDisplay: settlement
    }, global: global() })
    const rates = wrapper.get('[data-plaza-expression]')
    for (const value of ['Active now', '23:00', '08:00', 'Asia/Shanghai', '¥3.50', '¥7.00', '¥0.03']) expect(rates.text()).toContain(value)
    await rates.get('select').setValue('1')
    expect(rates.text()).toContain('Context > 128K')
    expect(rates.text()).toContain('¥14.00')
    await rates.get('select').setValue('2')
    expect(rates.text()).toContain('¥0.00')
    expect(rates.get('.tier').text()).not.toContain('Active now')
  })

  it('shows a task estimate from public facts and applies billing FX and the personal group rate once', async () => {
    const taskModel: PlazaModel = {
      ...model, task_pricing: [{
        name: 'Demo video', currency: 'USD', expression: 'u("seconds") * 0.2', settlement_rate: 7,
        fields: [{ key: 'seconds', type: 'number', unit: 'second', default: 5 }, { key: 'audio', type: 'boolean', default: false }],
        estimate: { amount: 1, tier: '480p', facts: { seconds: 5 } }
      }]
    }
    const wrapper = mount(PlazaPriceComparison, { props: {
      offers: [{ group: { ...group, user_rate_multiplier: 0.25 }, model: taskModel }], tokenUnit: '1M', priceDisplay: settlement
    }, global: global() })
    const rates = wrapper.get('[data-plaza-task-pricing]')
    expect(rates.text()).toContain('¥1.75')
    expect(rates.text()).toContain('$1.00')
    expect(rates.text()).toContain('1 USD = 7 CNY')
    expect(rates.text()).toContain('Group rate 0.25×')
    expect(rates.get('code').text()).toBe('u("seconds") * 0.2')
    expect(rates.text()).toContain('Estimate uses 5')
    expect(rates.text()).toContain('Estimate uses No')
  })

  it('keeps opaque expressions as variable prices with no inferred amounts', () => {
    const ruleModel: PlazaModel = {
      ...model, tariff_mode: 'expression', expression_pricing: { remaining: true }
    }
    const wrapper = mount(PlazaPriceComparison, { props: {
      offers: [{ group, model: ruleModel }], tokenUnit: '1M', priceDisplay: settlement
    }, global: global() })
    const rates = wrapper.get('[data-plaza-expression]')
    expect(rates.text()).toContain('The final price depends on your request and usage.')
    expect(rates.find('dd').exists()).toBe(false)
  })

  it('formats weekday peak windows from UTC predicates and bills each displayed tier in CNY', () => {
    const clock = (metric: string, operator: string, value: number) => ({ kind: 'clock' as const, metric, operator, value, timezone: 'UTC' })
    const peak = { all: [
      { all: [clock('weekday', '>=', 1), clock('weekday', '<=', 5)] },
      { any: [{ all: [clock('hour', '>=', 1), clock('hour', '<', 4)] }, { all: [clock('hour', '>=', 6), clock('hour', '<', 10)] }] }
    ] }
    const ruleModel: PlazaModel = { ...model, tariff_mode: 'expression', expression_pricing: {
      tiers: [{ name: 'peak', when: [peak], prices: { input: 2e-6, output: 8e-6 } },
        { name: 'off_peak', when: [{ not: peak }], prices: { input: 1e-6, output: 4e-6 } }]
    } }
    const wrapper = mount(PlazaPriceComparison, { props: {
      offers: [{ group, model: ruleModel }], tokenUnit: '1M', priceDisplay: settlement
    }, global: global('zh') })
    const rates = wrapper.get('[data-plaza-expression]')
    expect(rates.text()).toContain('工作日 01:00–04:00、06:00–10:00 UTC')
    expect(rates.text()).toContain('UTC 以外')
    expect(rates.text()).toContain('¥0.50')
    expect(rates.text()).toContain('¥4.00')
  })

  it('does not show settlement FX as a model-specific multiplier in the legacy comparison', () => {
    const modelWithFX: PlazaModel = { ...model, pricing: { ...model.pricing!, input_price: 14e-6, output_price: 56e-6 },
      official_pricing: { ...model.official_pricing!, currency: 'USD' } }
    const wrapper = mount(PlazaModelPricingTable, { props: {
      models: [modelWithFX], rateMultiplier: 0.5, priceDisplay: settlement
    }, global: global() })
    expect(wrapper.text()).toContain('¥7.00')
    expect(wrapper.text()).toContain('$2.00')
    expect(wrapper.find('[data-base-price-multipliers]').exists()).toBe(false)
  })
})
