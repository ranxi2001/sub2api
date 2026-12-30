import { describe, expect, it } from 'vitest'
import type { AdminGroup } from '@/types'
import type { ChannelModelPricing as Card } from '@/api/admin/channels'
import { draftFor, pricingIssue, modelOptions, pending, replaceRule, effectiveRate } from '../groupPrice'
import { needsReview, previewRates, reviewFields } from '../groupPriceReview'

const model = 'gpt-image-2'
const card = (models = [model], options: Partial<Card> = {}) =>
  ({ models, platform: 'openai', billing_mode: 'token', input_price: 1e-6, intervals: [], ...options }) as Card
const group = (...cards: Card[]) => ({
  id: 3, platform: 'openai', rate_multiplier: 0.1, allow_image_generation: true,
  model_pricing: cards
}) as AdminGroup

describe('one model across billing groups', () => {
  it('prioritizes models shared by groups and never proposes a wildcard as a new model', () => {
    const choices = modelOptions([group(card(['z-model', model])), group(card(['GPT-IMAGE-2'])), group(card(['abc*']))])
    expect(choices).toEqual([model, 'z-model'])
  })

  it('converts only the changed Token fields, preserves precision and supports an explicit zero', () => {
    const original = group(card([model], { output_price: 0.000001123456789012, image_input_price: 0 }))
    const draft = draftFor(original, model)
    expect(draft.values.input_price).toBe('1')
    expect(draft.values.image_input_price).toBe('0')
    expect(pending(draft)).toBe(false)
    draft.values.input_price = '0'
    draft.values.image_output_price = '12.5'
    expect(pending(draft)).toBe(true)
    const result = replaceRule(original, original, model, draft)
    expect(result[0]).toMatchObject({input_price: 0, output_price: 0.000001123456789012, image_output_price: 0.0000125})
    expect(original.model_pricing[0].input_price).toBe(1e-6)
  })

  it('keeps rates independent across groups and splits a shared card for one model', () => {
    const other = card(['gpt-5.5'])
    const original = group(other, card(['first', 'GPT-IMAGE-2'], { image_minimum_charge: 0.5, id: 12 }))
    const second = group(card([model], {billing_mode: 'image', per_request_price: 0.5}))
    const d = draftFor(original, model)
    expect(d.mode).toBe('token')
    expect(draftFor(second, model).mode).toBe('image')
    d.mode = 'image'
    d.values.image = '0.2'
    const current = group({...other, output_price: 2e-6}, original.model_pricing[1])
    const cards = replaceRule(original, current, model, d)
    expect(cards[0]).toEqual(current.model_pricing[0])
    expect(cards[1]).toMatchObject({models:['first'], input_price: 1e-6, image_minimum_charge: 0.5})
    expect(cards[2]).toMatchObject({models:['GPT-IMAGE-2'], billing_mode:'image', per_request_price:0.2, input_price:null})
    expect(cards[2].image_minimum_charge).toBeNull()
    expect(cards[2].id).toBeUndefined()
    expect(original.model_pricing[1].models).toEqual(['first','GPT-IMAGE-2'])
  })

  it('drops only the chosen name when restoring inherited pricing, including Claude names', () => {
    const original = group(card(['claude-opus-4-5', 'untouched']))
    const d = draftFor(original, 'Claude-Opus-4.5')
    expect(d.mode).toBe('token')
    d.mode = 'inherit'
    expect(replaceRule(original, original, 'Claude-Opus-4.5', d)).toEqual([card(['untouched'])])
  })

  it('keeps Token and unit amounts separate when switching back and forth', () => {
    const original = group()
    const draft = draftFor(original, model)
    expect(draft.mode).toBe('inherit')
    draft.mode = 'image'
    expect(pricingIssue(draft)).toBe('required')
    draft.values.image = '0'
    expect(pricingIssue(draft)).toBe('')
    expect(replaceRule(original, original, model, draft)[0].per_request_price).toBe(0)
    draft.mode = 'per_request'
    expect(pricingIssue(draft)).toBe('required')
    draft.mode = 'token'
    expect(replaceRule(original, original, model, draft)[0].per_request_price).toBeNull()
    draft.mode = 'inherit'
    expect(pending(draft)).toBe(false)
  })

  it.each(['-0.1','Infinity','1,0','1x','1e999','-'])('rejects invalid values (%s)', raw => {
    const d = draftFor(group(), model)
    d.mode = 'video'
    d.values.video = raw
    expect(pricingIssue(d)).toBe('invalid')
  })

  it('protects wildcard, tiered and ambiguous rules, and prevents stale writes', () => {
    const original = group(card())
    const d = draftFor(original, model)
    d.values.input_price = '2'
    expect(() => replaceRule(original, group(card([model], {input_price: 9})), model, d)).toThrow('conflict')
    expect(() => replaceRule(original, group(), model, d)).toThrow('conflict')
    const rules = [group(card(['gpt-*'])), group(card([model], { intervals: [{}] as Card['intervals'] })), group(card(), card())]
    for (const src of rules) {
      const locked = draftFor(src, model)
      expect(locked.locked).toBeTruthy()
      expect(() => replaceRule(src, src, model, locked)).toThrow()
    }
    expect(draftFor(original, model + ':latest').locked).toBeTruthy()
  })

  it('protects platform-specific rules and records a changed independent image rate as a conflict', () => {
    const before = group(card())
    const draft = draftFor(before, model)
    draft.values.input_price = '1.3'
    const changed = {...before, image_rate_independent:true, image_rate_multiplier:0.2}
    expect(() => replaceRule(before, changed, model, draft)).toThrow('conflict')
    expect(draftFor(group(card([model], {platform: 'gemini'})), model).locked).toBe('advanced')
    expect(draftFor({...before, platform:'composite'}, model).locked).toBe('advanced')
  })

  it('rejects a tiny non-zero amount that would silently underflow into a free price', () => {
    const draft = draftFor(group(card()), model)
    draft.values.input_price = '1e-320'
    expect(pricingIssue(draft)).toBe('invalid')
    draft.values.input_price = '0.00'
    expect(pricingIssue(draft)).toBe('')
  })

  it('selects the independent image rate only for image charges', () => {
    const g = {...group(), image_rate_independent:true, image_rate_multiplier:0.25}
    expect(effectiveRate(g,'image')).toBe(0.25)
    expect(effectiveRate(g,'token')).toBe(0.1)
  })
})

describe('group pricing review', () => {
  it('uses independent media rates only when an image was generated, and never scales a minimum', () => {
    const g = {...group(card()), image_rate_independent: true, image_rate_multiplier: 0.5}
    const d = draftFor(g, model)
    d.values.image_input_price = '4'
    d.values.image_minimum_charge = '0.1'
    expect(previewRates(g, d, 'image_input_price', 'CNY')).toEqual([
      { label: 'withoutOutput', rate: 0.1, value: 'CNY 0.4' },
      { label: 'withOutput', rate: 0.5, value: 'CNY 2' }
    ])
    expect(previewRates(g, d, 'input_price', 'USD')).toEqual([{ label:'after', rate:0.1, value:'USD 0.1' }])
    expect(previewRates(g, d, 'image_minimum_charge', 'CNY')).toEqual([])
    expect(previewRates(g, d, 'input_price')[0].value).toBe('0.1')
  })

  it('checks clearing a field or switching modes even with a single visible group', () => {
    const g = group(card())
    const d = draftFor(g, model)
    const rows = [{group: g, draft: d, failure: '' as const}]
    d.values.input_price = '2'
    expect(needsReview(rows, new Set())).toBe(false)
    expect(needsReview(rows, new Set([3]))).toBe(true)
    d.values.input_price = ''
    expect(needsReview(rows, new Set())).toBe(true)
    d.mode = 'video'
    d.values.video = '0.25'
    expect(needsReview(rows, new Set())).toBe(true)
    expect(reviewFields(d, d.initial)).toEqual(['input_price'])
    expect(reviewFields(d, d)).toEqual(['video'])
    d.mode = 'inherit'
    expect(needsReview(rows, new Set())).toBe(true)
    expect(reviewFields(d, d)).toEqual([])
  })
})
