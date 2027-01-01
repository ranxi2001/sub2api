import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { PriceRow } from '@/api/admin/priceCatalog'
import type { SettlementSettings } from '@/api/admin/settlementSettings'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import common from '@/i18n/locales/en/common'
import en from '@/i18n/locales/en/priceCatalog'
import editorWorkspace from '@/i18n/locales/en/priceCatalogEditor'
import Editor from '../../PriceCatalogEditor.vue'

const api = vi.hoisted(() => ({ quote: vi.fn() }))
vi.mock('@/api/admin/priceCatalog', () => ({ priceCatalogAPI: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41 } }) }))

const row: PriceRow = {
  model: 'example-text', source: 'builtin', litellm_provider: 'demo', currency: 'USD',
  input_cost_per_token: 1.25e-6, output_cost_per_token: 4e-6,
  cache_read_input_token_cost: 0, cache_creation_input_token_cost: 0,
}
const settlement: SettlementSettings = { currency: 'CNY', usdToCnyRate: 7.2 }
const field = (id: string) => `[data-testid="${id}"]`
const render = (props: Partial<InstanceType<typeof Editor>['$props']> = {}) => mount(Editor, {
  props: { row, settlement, error: '', busy: false, ...props },
  global: {
    plugins: [createPinia(), createI18n({ legacy: false, locale: 'en', messages: { en: { ...common,
      priceCatalog: { ...en, editorWorkspace },
    } } })],
    stubs: { BaseDialog: { props: ['show'], template: '<div v-if="show"><slot name="header" title-id="demo-title"/><slot/><slot name="footer"/></div>' } },
  },
})

describe('single model price editor', () => {
  beforeEach(() => api.quote.mockReset())
  afterEach(() => localStorage.clear())

  it('opens on pricing and updates yuan amounts without changing source rates', async () => {
    const editor = render({ row: { ...row, profile: { display_name: 'Demo' } } })
    const input = editor.get<HTMLInputElement>(field('base-input'))
    expect(editor.get(field('catalog-tab-tariffTitle')).attributes('aria-pressed')).toBe('true')
    expect(editor.get('button[form="global-price-edit"]').text()).toBe(en.save)
    expect(input.element.value).toBe('1.25')
    expect(editor.get(field('converted-input')).text()).toContain('CNY 9')
    expect(editor.get(field('converted-read')).text()).toContain('CNY 0')
    await input.setValue('2.5')
    expect(editor.get(field('converted-input')).text()).toContain('CNY 18')
    await editor.get('#global-price-edit').trigger('submit')
    expect(editor.emitted('save')?.[0][0]).toMatchObject({ model: 'example-text', input: 2.5, read: 0 })
    expect(editor.emitted('save')?.[0][0]).not.toHaveProperty('currency')
    expect(api.quote).not.toHaveBeenCalled()
    editor.unmount()
  })

  it('shows a NewAPI-style saved price summary before advanced editing', () => {
    const editor = render({ row: { ...row, tariff: { mode: 'token', time_pricing: {
      timezone: 'UTC', weekdays_only: true,
      periods: [{ start_time: '01:00:00', end_time: '04:00:00', multiplier: 2 }],
    } } } })
    const summary = editor.get(field('catalog-pricing-summary'))
    expect(summary.text()).toContain(editorWorkspace.summaryTitle)
    expect(summary.text()).toContain('USD 1.25')
    expect(summary.text()).toContain('UTC')
    expect(editor.get(field('catalog-pricing-summary-time')).text()).toContain('×2.00')
    editor.unmount()
  })

  it('saves explicit CNY while retaining entered prices and avoids guessing a missing USD exchange rate', async () => {
    const editor = render({ settlement: { currency: 'CNY', usdToCnyRate: 0 } })
    expect(editor.get(field('model-price-exchange')).text()).toBe(editorWorkspace.exchangeUnavailable)
    expect(editor.find(field('converted-input')).exists()).toBe(false)
    await editor.get(field('model-price-currency')).setValue('CNY')
    expect(editor.text()).toContain(editorWorkspace.currencyChanged)
    expect(editor.get<HTMLInputElement>(field('base-input')).element.value).toBe('1.25')
    expect(editor.find(field('converted-input')).exists()).toBe(false)
    await editor.get('#global-price-edit').trigger('submit')
    expect(editor.emitted('save')?.[0][0]).toMatchObject({ model: 'example-text', currency: 'CNY', input: 1.25, output: 4 })
    editor.unmount()
  })

  it('keeps inherited domestic defaults but respects an explicit USD price on the same row', () => {
    const domestic = { ...row, domestic: 'example-local', currency: undefined }
    const inherited = render({ row: domestic })
    expect(inherited.get<HTMLSelectElement>(field('model-price-currency')).element.value).toBe('CNY')
    expect(inherited.find(field('converted-input')).exists()).toBe(false)
    inherited.unmount()

    const explicit = render({ row: { ...domestic, currency: 'USD' } })
    expect(explicit.get<HTMLSelectElement>(field('model-price-currency')).element.value).toBe('USD')
    expect(explicit.get(field('converted-input')).text()).toContain('CNY 9')
    explicit.unmount()
  })

  it('opens directly on the estimate and displays both currencies returned by the server', async () => {
    api.quote.mockResolvedValue({ amount: 9, base: 9, currency: 'CNY', source_amount: 1.25, source_currency: 'USD' })
    const editor = render({ initialSection: 'quoteTitle' })
    expect(editor.get(field('catalog-tab-quoteTitle')).attributes('aria-pressed')).toBe('true')
    await editor.get(field('usage-p')).setValue('1000000')
    await editor.findAll('button').find(button => button.text() === en.quoteButton)!.trigger('click')
    await flushPromises()
    expect(api.quote).toHaveBeenCalledWith(expect.objectContaining({ model: 'example-text', input: 1.25, usage: expect.objectContaining({ p: 1000000 }) }))
    expect(editor.get(field('settlement-total')).text()).toBe('CNY 9')
    expect(editor.get(field('source-total')).text()).toBe('USD 1.25')
    expect(editor.emitted('save')).toBeUndefined()
    await editor.setProps({ settlement: { currency: 'CNY', usdToCnyRate: 8 } })
    expect(editor.find(field('settlement-total')).exists()).toBe(false)
    editor.unmount()
  })

  it('opens advanced pricing without enabling a hidden configuration switch first', async () => {
    const editor = render()
    await editor.get(field('tariff-mode')).setValue('per_request')
    await editor.get(field('tariff-per_request')).setValue('0.25')
    expect(editor.get(field('converted-per-request')).text()).toContain('CNY 1.8')
    await editor.get('#global-price-edit').trigger('submit')
    expect(editor.emitted('save')?.[0][0]).toMatchObject({ tariff: { mode: 'per_request', per_request: 0.25 } })
    await editor.get(field('tariff-mode')).setValue('expression')
    expect(editor.get(field('tariff-expression')).exists()).toBe(true)
    editor.unmount()
  })

  it('saves a reusable time-of-day multiplier with the catalog tariff', async () => {
    const editor = render()
    await editor.get('[data-testid="catalog-time-pricing"] input[type="checkbox"]').setValue(true)
    await editor.get('[data-testid="add-time-period"]').trigger('click')
    const clockInputs = editor.findAll<HTMLInputElement>('input[placeholder="HH:mm:ss"]')
    await clockInputs[0].setValue('01:00:00')
    await clockInputs[1].setValue('04:00:00')
    const multiplier = editor.get<HTMLInputElement>('[data-testid="catalog-time-pricing"] input[type="number"]')
    await multiplier.setValue('2')
    await editor.get('#global-price-edit').trigger('submit')
    expect(editor.emitted('save')?.[0][0]).toMatchObject({
      tariff: { mode: 'token', time_pricing: {
        timezone: 'Asia/Shanghai', weekdays_only: false,
        periods: [{ start_time: '01:00:00', end_time: '04:00:00', multiplier: 2 }],
      } },
    })
    editor.unmount()
  })

  it('requires CNY formula confirmation only for a CNY original price', async () => {
    const editor = render({ row: { ...row, tariff: { mode: 'expression', timezone: 'UTC', expression: 'base' } } })
    await editor.get(field('import-new-api')).trigger('click')
    expect(editor.find(field('new-api-source')).exists()).toBe(true)
    expect(editor.find(field('confirm-new-api-cny')).exists()).toBe(false)
    await editor.get(field('new-api-source')).setValue('tier("standard", p * 2)')
    await editor.get(field('model-price-currency')).setValue('CNY')
    expect(editor.find(field('new-api-source')).exists()).toBe(false)
    const confirmation = editor.get<HTMLInputElement>(field('confirm-new-api-cny'))
    expect(confirmation.element.checked).toBe(false)
    await confirmation.setValue(true)
    expect(editor.get<HTMLTextAreaElement>(field('new-api-source')).element.value).toBe('')
    editor.unmount()
  })

  it('announces the editor independently and persists dismissal', async () => {
    const { pricingModelEditor, priceRules } = NEW_FEATURE_NOTICES
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([priceRules]))
    const editor = render()
    const notice = editor.findAllComponents(NewFeatureBadge).find(badge => badge.props('noticeId') === pricingModelEditor)!
    await notice.get('button').trigger('click')
    editor.unmount()
    const reopened = render()
    const editorNotice = reopened.findAllComponents(NewFeatureBadge).find(badge => badge.props('noticeId') === pricingModelEditor)!
    expect(editorNotice.find('button').exists()).toBe(false)
    expect(JSON.parse(localStorage.getItem('sub2api:new-feature-notices:v1:41') ?? '[]')).toEqual([priceRules, pricingModelEditor])
    reopened.unmount()
  })
})
