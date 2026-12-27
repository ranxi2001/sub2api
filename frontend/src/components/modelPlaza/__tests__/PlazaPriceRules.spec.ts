import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import type { ModelPlazaGroup, PlazaModel, PlazaPriceRules } from '@/api/modelPlaza'
import dashboard from '@/i18n/locales/en/dashboard'
import PlazaCatalogResults from '../PlazaCatalogResults.vue'
import PlazaPriceComparison from '../PlazaPriceComparison.vue'
import PlazaPriceRulesView from '../PlazaPriceRules.vue'
import { buildCatalog } from '../plazaCatalog'

const rules: PlazaPriceRules = {
  timezone: 'Asia/Shanghai',
  base: { input: 1e-6, output: 2e-6, read: 1e-7, write: 0 },
  tiers: [
    { name: 'Long', when: [{ field: 'context', op: 'gt', value: 200000 }], prices: { input: 2e-6, output: 3e-6, read: 1e-7, write: 0 } },
    { name: 'Thinking', when: [{ field: 'param', op: 'is', key: 'thinking.type', values: ['enabled'] }], prices: { input: 1e-6, output: 5e-6, read: 1e-7, write: 0, audio_input: 7e-6 } }
  ],
  adjustments: [
    { name: 'Launch', multiplier: 0.9, included: true },
    { name: 'Weekend', when: [{ field: 'weekday', values: ['0', '6'] }], multiplier: 0.8, active: false },
    { name: 'Night', when: [{ field: 'time', from: '23:00', to: '08:00' }], multiplier: 0.5, active: true },
    { name: 'Search', when: [{ field: 'param', op: 'contains', key: 'tools.*.type', values: ['web_search'] }], fee: 0.01 },
    { name: 'Selected', when: [{ field: 'header' }], multiplier: 0.7 }
  ],
  min_charge: 0.001
}
const model = {
  name: 'demo', platform: 'openai', tariff_mode: 'rules', price_rules: rules,
  pricing: { billing_mode: 'token', input_price: 1e-6, output_price: 2e-6, cache_write_price: 0, cache_read_price: 1e-7, image_output_price: null, per_request_price: null, intervals: [] },
  official_pricing: null
} as unknown as PlazaModel
const group = { id: 1, name: 'Main', platform: 'openai', rate_multiplier: 1, models: [model] } as unknown as ModelPlazaGroup
const global = () => ({ plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: dashboard } })] })

describe('plaza price rules', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('lists tiers, discounts and fees with their conditions', () => {
    const wrapper = mount(PlazaPriceRulesView, { props: { rules, scale: 1_000_000 }, global: global() })
    const [head, ...rows] = wrapper.findAll('tr').map(row => row.findAll('th, td').map(cell => cell.text()))
    expect(head).toEqual(['Price tiers', 'Input', 'Output', 'Cache read', 'Cache write', 'Audio input'])
    expect(rows[0][0]).toBe('LongContext > 200K')
    expect(rows[0].slice(1, 3)).toEqual(['$2.00', '$3.00'])
    // Without its own audio price a tier uses its input price.
    expect(rows.map(row => row[5])).toEqual(['$2.00', '$7.00', '$1.00'])
    expect(rows[2][0]).toBe('Other requests')
    const items = wrapper.findAll('li').map(item => item.text())
    expect(items[0]).toContain('Included in the prices above')
    expect(items[1]).toContain('Weekends')
    expect(items[2]).toContain('Active now')
    expect(items[3]).toContain('+$0.01 per request')
    expect(items[4]).toContain('Selected requests')
    expect(items[5]).toBe('At least $0.001 per request')
    expect(wrapper.text()).toContain('Times are in Asia/Shanghai')
  })

  it('lists prices per second without empty token columns', () => {
    const video: PlazaPriceRules = {
      base: { input: 0, output: 0, read: 0, write: 0, per_request: 0.07 },
      tiers: [{ name: '1080p', when: [{ field: 'param', op: 'is', key: 'resolution', values: ['1080p'] }], prices: { input: 0, output: 0, read: 0, write: 0, per_request: 0.15 } }]
    }
    const wrapper = mount(PlazaPriceRulesView, { props: { rules: video, scale: 1_000_000, unit: 'second' }, global: global() })
    const rows = wrapper.findAll('tr').map(row => row.findAll('th, td').map(cell => cell.text()))
    expect(rows[0]).toEqual(['Price tiers', 'Per second'])
    expect(rows.slice(1).map(row => row[1])).toEqual(['$0.15', '$0.07'])
    const mixed = mount(PlazaPriceRulesView, { props: { rules: { ...rules, base: { ...rules.base, per_request: 0.01 } }, scale: 1_000_000 }, global: global() })
    expect(mixed.get('tr').findAll('th').at(-1)!.text()).toBe('Per request')
    expect(mixed.findAll('td').at(-1)!.text()).toBe('$0.01')
  })

  it('marks cards whose listed prices are not the whole story', () => {
    const entries = buildCatalog([group])
    for (const view of ['grid', 'table'] as const) {
      const wrapper = mount(PlazaCatalogResults, { props: { entries, view, unit: '1M' } as never, global: global() })
      const badges = wrapper.get('[data-plaza-rule-badges]').findAll('li').map(item => item.text())
      expect(badges).toEqual(['Night 0.5× Active now', 'Weekend 0.8×', '+3'])
      wrapper.unmount()
    }
    const plain = buildCatalog([{ ...group, models: [{ ...model, price_rules: undefined, tariff_mode: 'token' }] }])
    expect(mount(PlazaCatalogResults, { props: { entries: plain, view: 'grid', unit: '1M' } as never, global: global() }).find('[data-plaza-rule-badges]').exists()).toBe(false)
  })

  it('explains the rules next to the group prices', () => {
    const other = { ...group, id: 2, name: 'Special' }
    const offers = [{ group: other, model: { ...model, tariff_mode: 'token' as const, price_rules: undefined } }, { group, model }]
    const wrapper = mount(PlazaPriceComparison, { props: { offers, tokenUnit: '1M' }, global: global() })
    expect(wrapper.findAll('[data-plaza-rules]')).toHaveLength(1)
    const rows = wrapper.findAll('[data-plaza-offer]')
    expect(rows[0].find('[data-plaza-rule-badges]').exists()).toBe(false)
    expect(rows[1].find('[data-plaza-rule-badges]').exists()).toBe(true)
  })
})
