import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/locales/en/priceCatalog'
import common from '@/i18n/locales/en/common'
import dashboard from '@/i18n/locales/en/dashboard'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import PriceCatalogEditor from '@/components/admin/PriceCatalogEditor.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import PriceCatalogView from '@/views/admin/PriceCatalogView.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), quote: vi.fn() }))
vi.mock('@/api/admin/priceCatalog', () => ({ priceCatalogAPI: api }))
vi.mock('@/api/admin/settlementSettings', () => ({ settlementSettingsAPI: { get: async () => ({ currency: 'USD', usdToCnyRate: 0 }) } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))

const card = {
  model: 'demo', source: 'manual', litellm_provider: 'demo', input_cost_per_token: 1e-6, output_cost_per_token: 2e-6,
  cache_read_input_token_cost: 0, cache_creation_input_token_cost: 0
} as const
const quote = {
  amount: 0.5, base: 1, currency: 'USD', matched: ['Night discount'], expression: 'base * 0.5',
  steps: [{ kind: 'tier', amount: 1 }, { kind: 'multiplier', name: 'Night discount', value: 0.5, amount: 0.5 }],
  compare: [{ context: 200000, output: 1000, amount: 0.2 }, { context: 200001, output: 1000, amount: 0.4, matched: ['Long context'] }]
}

function open(row: object, rows: object[] = []) {
  return mount(PriceCatalogEditor, {
    attachTo: document.body,
    props: { row, rows, error: '', busy: false } as never,
    global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { ...common, ...dashboard, priceCatalog: en } } })],
      stubs: { NewFeatureBadge: true, BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } }
    }
  })
}
async function preview() {
  await vi.advanceTimersByTimeAsync(500)
  await flushPromises()
}

describe('price rules in the catalog editor', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    api.quote.mockReset()
    api.quote.mockResolvedValue(quote)
  })
  afterEach(() => vi.useRealTimers())

  it('charges per second or image, also by rules', async () => {
    const wrapper = open({ ...card, tariff: { mode: 'per_request', per_request: 0.07, unit: 'second' } })
    await wrapper.get('[data-testid="catalog-tab-tariffTitle"]').trigger('click')
    const unit = () => wrapper.get<HTMLSelectElement>('[data-testid="tariff-unit"]')
    expect(unit().element.value).toBe('second')
    expect(wrapper.get('[data-testid="fixed-hint"]').text()).toContain('5 seconds cost five times this')
    await wrapper.get('[data-testid="usage-units"]').setValue('5')
    await wrapper.findAll('button').find(button => button.text() === en.quoteButton)!.trigger('click')
    await flushPromises()
    expect(api.quote).toHaveBeenLastCalledWith(expect.objectContaining({
      tariff: { mode: 'per_request', per_request: 0.07, unit: 'second' }, usage: expect.objectContaining({ units: 5 })
    }))
    await wrapper.get('[data-testid="tariff-mode"]').setValue('rules')
    await unit().setValue('image')
    await wrapper.get('[data-testid="rule-by-value"]').trigger('click')
    await wrapper.get('[data-testid="by-value-key"]').setValue('x-priority')
    await wrapper.get('[data-testid="by-value-value"]').setValue('fast')
    await wrapper.get('[data-testid="by-value-multiplier"]').setValue('2')
    await wrapper.get('[data-testid="by-value-add"]').trigger('click')
    await preview()
    expect(api.quote.mock.lastCall![0].tariff).toMatchObject({ mode: 'rules', per_request: 0.07, unit: 'image' })
    await wrapper.get('[data-testid="tariff-per_request"]').setValue('')
    await preview()
    expect(api.quote.mock.lastCall![0].tariff).not.toHaveProperty('unit')
  })

  it('sets a multiplier for each value of a request header', async () => {
    const wrapper = open(card)
    await wrapper.get('[data-testid="catalog-tab-tariffTitle"]').trigger('click')
    await wrapper.get('[data-testid="catalog-tariff-editor"] input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-testid="tariff-mode"]').setValue('rules')
    await wrapper.get('[data-testid="tariff-timezone"]').setValue('Asia/Shanghai')
    await wrapper.get('[data-testid="rule-by-value"]').trigger('click')
    const add = () => wrapper.get<HTMLButtonElement>('[data-testid="by-value-add"]')
    await wrapper.get('[data-testid="by-value-value"]').setValue('fast')
    await wrapper.get('[data-testid="by-value-multiplier"]').setValue('2.5')
    expect(add().element.disabled).toBe(true)
    await wrapper.get('[data-testid="by-value-key"]').setValue('x-priority')
    await wrapper.get('[data-testid="by-value-more"]').trigger('click')
    expect(add().element.disabled).toBe(true)
    await wrapper.findAll('[data-testid="by-value-value"]')[1].setValue('flex')
    await wrapper.findAll('[data-testid="by-value-multiplier"]')[1].setValue('0.5')
    await add().trigger('click')
    expect(wrapper.find('[data-testid="value-multipliers"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="rule-adjustment"]')).toHaveLength(2)
    expect(document.activeElement).toBe(wrapper.findAll('[data-testid="rule-adjustment"]')[1].get('[data-testid="rule-name"]').element)
    await preview()
    expect(api.quote.mock.calls[0][0].tariff.rules.adjustments).toEqual([
      { name: 'fast', when: [{ field: 'header', op: 'is', key: 'x-priority', values: ['fast'] }], multiplier: 2.5 },
      { name: 'flex', when: [{ field: 'header', op: 'is', key: 'x-priority', values: ['flex'] }], multiplier: 0.5 }
    ])
  })

  it('builds rules from templates, previews them and saves', async () => {
    const wrapper = open(card)
    await wrapper.get('[data-testid="catalog-tab-tariffTitle"]').trigger('click')
    await wrapper.get('[data-testid="catalog-tariff-editor"] input[type="checkbox"]').setValue(true)
    await wrapper.get('[data-testid="tariff-mode"]').setValue('rules')
    expect(wrapper.get<HTMLInputElement>('[data-testid="tariff-timezone"]').element.value).not.toBe('')
    await wrapper.get('[data-testid="tariff-timezone"]').setValue('Asia/Shanghai')
    await preview()
    expect(api.quote).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="preview-note"]').text()).toBe(en.rules.problems.empty)

    await wrapper.get('[data-testid="rule-template-longContext"]').trigger('click')
    await wrapper.get('[data-testid="rule-template-night"]').trigger('click')
    expect(wrapper.get<HTMLInputElement>('[data-testid="tier-read"]').element.placeholder).toBe('0')
    await wrapper.get('[data-testid="tier-input"]').setValue('4')
    await preview()
    const tariff = {
      mode: 'rules', timezone: 'Asia/Shanghai',
      rules: {
        tiers: [{ name: 'Long context', when: [{ field: 'context', op: 'gt', value: 200000 }], prices: { input: 4, output: 3 } }],
        adjustments: [{ name: 'Night discount', when: [{ field: 'time', from: '23:00', to: '08:00' }], multiplier: 0.5 }]
      }
    }
    expect(api.quote).toHaveBeenCalledTimes(1)
    expect(api.quote.mock.calls[0][0]).toMatchObject({ model: 'demo', input: 1, compare: true, tariff })
    const rows = wrapper.get('[data-testid="price-compare"]').findAll('tbody tr').map(row => row.text())
    expect(rows[0]).toContain('200K')
    expect(rows[0]).toContain(en.rules.basePrice)
    expect(rows[1]).toContain('Long context')

    await wrapper.get('#global-price-edit').trigger('submit')
    expect(wrapper.emitted('save')?.[0][0]).toMatchObject({ model: 'demo', tariff })
    wrapper.unmount()
  })

  it('points at an incomplete rule instead of saving', async () => {
    const wrapper = open({ ...card, tariff: { mode: 'rules', timezone: 'UTC', rules: { min_charge: 0.1 } } })
    await wrapper.get('[data-testid="add-adjustment"]').trigger('click')
    await wrapper.get('[data-testid="rule-adjustment"] [data-testid="rule-name"]').setValue('Half')
    await wrapper.get('#global-price-edit').trigger('submit')
    expect(wrapper.emitted('save')).toBeUndefined()
    expect(wrapper.get('[data-testid="catalog-tab-tariffTitle"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-testid="rule-adjustment"]').classes()).toContain('wrong')
    expect(wrapper.get('[role="alert"]').text()).toBe('Discount or surcharge 1: ' + en.rules.problems.effect)
    await wrapper.get('[data-testid="rule-multiplier"]').setValue('0.5')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="rule-adjustment"]').text()).toContain('50% cheaper')
    await wrapper.get('#global-price-edit').trigger('submit')
    expect(wrapper.emitted('save')?.[0][0]).toMatchObject({ tariff: { rules: { min_charge: 0.1, adjustments: [{ name: 'Half', multiplier: 0.5 }] } } })
    wrapper.unmount()
  })

  it('copies rules from another model and warns about a tier that is never used', async () => {
    const tier = (name: string, value: number) => ({ name, when: [{ field: 'context', op: 'gt', value }], prices: { input: 1 } })
    const own = { ...card, tariff: { mode: 'rules', timezone: 'UTC', rules: { tiers: [tier('From 100', 100)] } } }
    const wrapper = open(own, [own, { ...card, model: 'other', tariff: { mode: 'rules', timezone: 'UTC', rules: { tiers: [tier('From 200', 200)], min_charge: 1 } } }, { ...card, model: 'plain' }])
    const select = wrapper.get('[data-testid="rules-copy-from"]')
    expect(select.findAll('option').map(option => option.attributes('value'))).toEqual(['', 'other'])
    await select.setValue('other')
    expect(wrapper.findAll('[data-testid="rule-tier"]')).toHaveLength(2)
    expect(wrapper.get('[data-testid="rule-covered"]').text()).toContain('From 100')
    expect(wrapper.get<HTMLInputElement>('[data-testid="rule-min-charge"]').element.value).toBe('1')
    wrapper.unmount()
  })

  it('converts rules into an expression and can go back', async () => {
    const wrapper = open({ ...card, tariff: { mode: 'rules', timezone: 'UTC', rules: { min_charge: 0.1 } } })
    await wrapper.get('[data-testid="rules-to-expression"]').trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLSelectElement>('[data-testid="tariff-mode"]').element.value).toBe('expression')
    expect(wrapper.get<HTMLTextAreaElement>('[data-testid="tariff-expression"]').element.value).toBe('base * 0.5')
    await wrapper.get('[data-testid="tariff-mode"]').setValue('rules')
    expect(wrapper.get<HTMLInputElement>('[data-testid="rule-min-charge"]').element.value).toBe('0.1')
    wrapper.unmount()
  })

  it('sends the simulated request and explains the amount', async () => {
    const wrapper = open({ ...card, tariff: { mode: 'rules', timezone: 'UTC', rules: {
      adjustments: [{ name: 'Partner', when: [{ field: 'header', op: 'is', key: 'x-plan', values: ['gold'] }], multiplier: 0.5 }]
    } } })
    await wrapper.get('[data-testid="usage-sample-long"]').trigger('click')
    await wrapper.get('[data-testid="quote-tier"]').setValue('priority')
    await wrapper.get('[data-testid="quote-effort"]').setValue('high')
    await wrapper.get('[data-testid="quote-headers"]').setValue('X-Plan: gold\nbroken')
    await wrapper.get('[data-testid="quote-request"]').setValue('{broken')
    const run = wrapper.findAll('button').find(button => button.text() === en.quoteButton)!
    await run.trigger('click')
    expect(api.quote).not.toHaveBeenCalled()
    expect(wrapper.get('[role="alert"]').text()).toBe(en.rules.invalidRequest)
    await wrapper.get('[data-testid="quote-request"]').setValue('{"stream": true}')
    await run.trigger('click')
    await flushPromises()
    expect(api.quote.mock.calls[0][0]).toMatchObject({
      usage: { p: 300000, c: 2000, requests: 1 }, service_tier: 'priority', effort: 'high', compare: true,
      request: { stream: true }, headers: { 'X-Plan': 'gold' }
    })
    expect(wrapper.get('[data-testid="quote-steps"]').findAll('li').map(item => item.text())).toEqual(['Prices: Base pricesUSD 1', 'Night discount × 0.5USD 0.5'])
    wrapper.unmount()
  })

  it('shows where an expression is wrong', async () => {
    const wrapper = open({ ...card, tariff: { mode: 'expression', timezone: 'UTC', expression: 'base' } })
    await wrapper.get('[data-testid="catalog-tab-tariffTitle"]').trigger('click')
    api.quote.mockRejectedValue({ reason: 'INVALID_PRICE_EXPRESSION', message: 'raw', metadata: { kind: 'unknown_name', name: 'basis', position: '4' } })
    await wrapper.get('[data-testid="tariff-expression"]').setValue('  1 +\nbasis')
    await preview()
    const problem = wrapper.get('[data-testid="expression-problem"]')
    expect(problem.text()).toContain('Line 2, character 1: There is no variable named basis.')
    const field = wrapper.get<HTMLTextAreaElement>('[data-testid="tariff-expression"]').element
    await problem.get('button').trigger('click')
    expect(field.value.slice(field.selectionStart, field.selectionEnd)).toBe('basis')
    wrapper.unmount()
  })

  it('announces price rules once, wherever the notice is dismissed', async () => {
    const { catalogProfiles, priceRules } = NEW_FEATURE_NOTICES
    localStorage.setItem('sub2api:new-feature-notices:v1:1', JSON.stringify([catalogProfiles]))
    const status = { revision: 1, url: '', hash: '', pending_hash: '', minutes: 0, result: '' }
    api.get.mockResolvedValue({ managed: true, status, rows: [card], changes: [], reference_sources: [], reference_urls: [] })
    const show = async () => {
      const wrapper = mount(PriceCatalogView, {
        global: {
          plugins: [createPinia(), createI18n({ legacy: false, locale: 'en', messages: { en: { ...common, ...dashboard, priceCatalog: en } } })],
          stubs: { BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } }
        }
      })
      await flushPromises()
      await wrapper.get('[data-model="demo"] button').trigger('click')
      await wrapper.get('[data-testid="catalog-tab-tariffTitle"]').trigger('click')
      const badges = (id: string) => wrapper.findAllComponents(NewFeatureBadge).filter(badge => badge.props('noticeId') === id)
        .flatMap(badge => badge.findAll('[data-testid="new-feature-badge"]'))
      return { wrapper, badges }
    }
    for (const entry of [0, 1]) {
      localStorage.setItem('sub2api:new-feature-notices:v1:1', JSON.stringify([catalogProfiles]))
      const first = await show()
      expect(first.badges(catalogProfiles)).toHaveLength(0)
      expect(first.badges(priceRules)).toHaveLength(2)
      await first.badges(priceRules)[entry].trigger('click')
      expect(first.badges(priceRules)).toHaveLength(0)
      first.wrapper.unmount()
      const later = await show()
      expect(later.badges(priceRules)).toHaveLength(0)
      later.wrapper.unmount()
    }
    localStorage.clear()
  })
})
