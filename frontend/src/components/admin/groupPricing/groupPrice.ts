import type { BillingMode, ChannelModelPricing as Card } from '@/api/admin/channels'
import type { AdminGroup } from '@/types'
import { createDefaultTimePricingForm, mTokToPerToken, perTokenToMTok, type PricingFormEntry } from '@/components/admin/channel/types'

const emptyGroupPricing = (): PricingFormEntry => ({
  models: [],
  billing_mode: 'token',
  input_price: null,
  output_price: null,
  cache_write_price: null,
  cache_write_1h_price: null,
  cache_write_12h_price: null,
  cache_read_price: null,
  reasoning_effort_multipliers: null,
  image_input_price: null,
  image_output_price: null,
  per_request_price: null,
  intervals: [],
  time_pricing: createDefaultTimePricingForm(),
})

export const addGroupPricing = (entries: PricingFormEntry[]) =>
  entries.push(emptyGroupPricing())

export type PriceMode = BillingMode | 'inherit'
export const primaryFields = ['input_price', 'output_price', 'image_input_price', 'image_output_price'] as const
export const cacheFields = ['cache_read_price', 'cache_write_price', 'cache_write_1h_price', 'cache_write_12h_price'] as const
const tokenFields = [...primaryFields, ...cacheFields] as const
export type PriceField = typeof tokenFields[number] | 'image_minimum_charge' | Exclude<BillingMode, 'token'>
type Values = Partial<Record<PriceField, string>>

export interface PriceDraft {
  mode: PriceMode
  values: Values
  initial: { mode: PriceMode; values: Values }
  rule?: Card
  locked: '' | 'sharedPattern' | 'advanced' | 'tagFallback'
}

function key(name: string) {
  const s = name.trim().toLowerCase()
  return s.startsWith('claude-') ? s.replace(/\./g, '-') : s
}

export function validModel(value: string) {
  const id = key(value)
  return !!id && !id.includes('*') && !id.startsWith('deepseek-tools-')
}

export function modelOptions(groups: AdminGroup[]) {
  const counts = new Map<string, { label: string; count: number }>()
  for (const group of groups) {
    const seen = new Set<string>()
    for (const name of (group.model_pricing ?? []).flatMap(card => card.models)) {
      const id = key(name)
      if (!validModel(id) || seen.has(id)) continue
      seen.add(id)
      const entry = counts.get(id) ?? { label: name.trim(), count: 0 }
      entry.count++
      counts.set(id, entry)
    }
  }
  return [...counts.values()].sort((a,b) => b.count - a.count).map(entry => entry.label)
}

function matches(cards: Card[], id: string) {
  return cards.filter(card => card.models.some(name => {
    const pattern = key(name)
    return pattern.endsWith('*') ? id.startsWith(pattern.slice(0, -1)) : pattern === id
  }))
}

function readValues(rule?: Card): Values {
  const values: Values = {}
  if (!rule) return values
  if (!rule.billing_mode || rule.billing_mode === 'token') {
    for (const field of tokenFields) values[field] = String(perTokenToMTok(rule[field]) ?? '')
    values.image_minimum_charge = String(rule.image_minimum_charge ?? '')
  } else {
    values[rule.billing_mode] = String(rule.per_request_price ?? '')
  }
  return values
}

// The editor owns a single exact model. Never silently broaden it to a prefix,
// an aliased model, or one of several platform-specific rules.
export function draftFor(group: AdminGroup, model: string): PriceDraft {
  const id = key(model)
  const cards = group.model_pricing ?? []
  const direct = matches(cards, id)
  const colon = id.lastIndexOf(':')
  const fallback = !direct.length && colon > 0 && colon < id.length - 1
    ? matches(cards, id.slice(0, colon))[0] : undefined
  const rule = direct[0] ?? fallback
  let locked: PriceDraft['locked'] = ''
  if (fallback) locked = 'tagFallback'
  else if (rule && !rule.models.some(name => key(name) === id)) locked = 'sharedPattern'
  else if (!validModel(id) || direct.length > 1 ||
    group.platform === 'composite' || (rule?.platform && rule.platform !== group.platform) ||
    rule?.intervals?.length || rule?.time_pricing?.periods?.length ||
    Object.keys(rule?.reasoning_effort_multipliers ?? {}).length ||
    rule?.fast_multiplier != null || rule?.flex_multiplier != null || rule?.ultrafast_multiplier != null) {
    locked = 'advanced'
  }
  const mode = rule ? (rule.billing_mode || 'token') : 'inherit'
  const values = readValues(rule)
  return { mode, values, initial: { mode, values: { ...values } }, rule, locked }
}

export function priceFields(mode: PriceMode): PriceField[] {
  if (mode === 'inherit') return []
  return mode === 'token' ? [...tokenFields, 'image_minimum_charge'] : [mode]
}

export function changedFields({mode, initial, values}: PriceDraft) {
  return priceFields(mode).filter(k => (values[k] ?? '').trim() !== (initial.values[k] ?? ''))
}

export function pending(draft: PriceDraft) {
  return draft.mode !== draft.initial.mode || changedFields(draft).length > 0
}

export function priceFieldIssue({ mode, values, locked }: PriceDraft, field: PriceField) {
  if (locked || mode === 'inherit') return ''
  const raw = values[field]?.trim()
  if (!raw) return mode === 'token' ? '' : 'required'
  if (!/^(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?$/i.test(raw) || !Number.isFinite(Number(raw))) return 'invalid'
  const unitPrice = mode === 'token' && field !== 'image_minimum_charge' ? mTokToPerToken(raw) : Number(raw)
  if (unitPrice === 0 && /[1-9]/.test(raw.split(/e/i)[0])) return 'tooSmall'
  if (field === 'image_minimum_charge' && (Number(raw) > 1000 || Number(Number(raw).toFixed(8)) !== Number(raw))) {
    return 'minimumInvalid'
  }
  return ''
}

export function pricingIssue(draft: PriceDraft) {
  for (const field of priceFields(draft.mode)) {
    const issue = priceFieldIssue(draft, field)
    if (issue) return issue === 'tooSmall' ? 'invalid' : issue
  }
  return ''
}

export function effectiveRate(group: AdminGroup, mode: PriceMode) {
  if (mode === 'image' && group.image_rate_independent) return group.image_rate_multiplier
  if (mode === 'video' && group.video_rate_independent) return group.video_rate_multiplier
  return group.rate_multiplier
}

function singleCard(group: AdminGroup, name: string, draft: PriceDraft, mode: BillingMode): Card {
  const card: Card = {
    platform: group.platform, models: [name], billing_mode: mode,
    input_price: null, output_price: null, image_input_price: null, image_output_price: null,
    cache_write_price: null, cache_write_1h_price: null, cache_write_12h_price: null, cache_read_price: null,
    image_minimum_charge: null, per_request_price: null, intervals: [], time_pricing: null,
  }
  if (mode !== 'token') {
    card.per_request_price = Number(draft.values[mode])
    return card
  }
  for (const field of tokenFields) {
    const raw = draft.values[field]?.trim()
    // A round trip through the form's display precision must not change untouched prices.
    card[field] = raw === draft.initial.values[field] ? draft.rule?.[field] ?? null : mTokToPerToken(raw)
  }
  const minimum = draft.values.image_minimum_charge?.trim()
  if (minimum) card.image_minimum_charge = Number(minimum)
  return card
}

// PUT replaces the group's entire array. Re-read before saving, carry forward
// unrelated cards, and stop if another editor changed this model or its rate.
export function replaceRule(before: AdminGroup, latest: AdminGroup, model: string, draft: PriceDraft) {
  const current = draftFor(latest, model)
  if (current.locked || draft.locked || before.id !== latest.id || before.platform !== latest.platform ||
    before.rate_multiplier !== latest.rate_multiplier ||
    effectiveRate(before, 'image') !== effectiveRate(latest, 'image') ||
    effectiveRate(before, 'video') !== effectiveRate(latest, 'video') ||
    JSON.stringify(current.rule) !== JSON.stringify(draft.rule)) throw new Error('conflict')
  if (pricingIssue(draft)) throw new Error('invalid')
  const next: Card[] = []
  let name = model.trim()
  for (const card of latest.model_pricing ?? []) {
    if (card !== current.rule) {
      next.push(card)
      continue
    }
    const others = card.models.filter(m => key(m) !== key(name))
    name = card.models.find(m => key(m) === key(model)) ?? name
    if (others.length) next.push({ ...card, models: others })
  }
  if (draft.mode !== 'inherit') next.push(singleCard(latest, name, draft, draft.mode))
  return next
}
