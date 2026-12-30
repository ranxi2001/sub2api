import type { PriceCondition, PriceRules } from '@/utils/priceRules'
import { comparisons } from '@/utils/priceRules'

/** Inputs keep what was typed, so an empty price is not mistaken for zero. */
export type Amount = number | string

export const basePrices = ['input', 'output', 'read', 'write'] as const
export const extraPrices = [
  'write_5m', 'write_30m', 'write_1h', 'write_12h',
  'image_input', 'image_cached', 'image_output', 'audio_input', 'audio_cached', 'audio_output', 'per_request'
] as const
export type RulePrice = typeof basePrices[number] | typeof extraPrices[number]

export const rateLabels = {
  write_5m: 'write5m', write_30m: 'write30m', write_1h: 'write1h', write_12h: 'write12h',
  per_request: 'flatPrice', storage_per_hour: 'storagePerHour', image_input: 'imageInput', image_cached: 'imageCached',
  image_output: 'imageOutput', audio_input: 'audioInput', audio_cached: 'audioCached', audio_output: 'audioOutput',
} as const
export const rateGroups = [
  { label: 'cacheRates', fields: ['write_5m', 'write_30m', 'write_1h', 'write_12h', 'storage_per_hour'] },
  { label: 'mediaRates', fields: ['image_input', 'image_cached', 'image_output', 'audio_input', 'audio_cached', 'audio_output'] },
] as const

// Blank dimensions follow the same four base rates in the card and the rule tiers.
export const rateBase = {
  write_5m: 'write', write_30m: 'write', write_1h: 'write', write_12h: 'write',
  image_input: 'input', audio_input: 'input', image_cached: 'read', audio_cached: 'read', image_output: 'output', audio_output: 'output'
} as const satisfies Record<Exclude<typeof extraPrices[number], 'per_request'>, typeof basePrices[number]>

export const conditionFields = ['context', 'output', 'time', 'weekday', 'date', 'service_tier', 'effort', 'param', 'header'] as const
export type ConditionField = typeof conditionFields[number]
export const textOps = ['is', 'is_not', 'contains', 'exists', 'missing', 'gt', 'gte', 'lt', 'lte'] as const
export const serviceTiers = ['standard', 'priority', 'flex', 'ultrafast'] as const
export const efforts = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'] as const

export interface DraftCondition {
  id: number
  field: ConditionField
  op: string
  key: string
  value: Amount
  values: string[]
  /** Comma-separated values of a request field. */
  text: string
  from: string
  to: string
}
export interface DraftTier {
  id: number
  name: string
  when: DraftCondition[]
  prices: Partial<Record<RulePrice, Amount>>
}
export interface DraftAdjustment {
  id: number
  name: string
  when: DraftCondition[]
  multiplier: Amount
  fee: Amount
}
export interface RulesDraft {
  tiers: DraftTier[]
  adjustments: DraftAdjustment[]
  combine: 'all' | 'first'
  min_charge: Amount
}
export type RuleKind = 'tiers' | 'adjustments' | 'rules'

/** Says which rule to correct. Code is a text of priceCatalog.rules.problems. */
export class RuleProblem extends Error {
  constructor(readonly kind: RuleKind, readonly index: number, readonly code: string) {
    super(code)
  }
}

let lastId = 0
const nextId = () => ++lastId

export function draftCondition(field: ConditionField, source: Partial<PriceCondition> = {}): DraftCondition {
  const numeric = field === 'context' || field === 'output'
  const values = source.values ?? []
  return {
    id: nextId(), field, op: source.op ?? (numeric ? 'gt' : 'is'), key: source.key ?? '', value: source.value ?? '',
    values: [...values], text: values.join(', '), from: source.from ?? '', to: source.to ?? ''
  }
}

const draftConditions = (when: PriceCondition[] = []) => when.map(item => draftCondition(item.field as ConditionField, item))

export function toDraft(rules?: PriceRules | null): RulesDraft {
  return {
    tiers: (rules?.tiers ?? []).map(tier => ({ id: nextId(), name: tier.name, when: draftConditions(tier.when), prices: { ...tier.prices } })),
    adjustments: (rules?.adjustments ?? []).map(rule => ({
      id: nextId(), name: rule.name, when: draftConditions(rule.when), multiplier: rule.multiplier ?? '', fee: rule.fee ?? ''
    })),
    combine: rules?.combine === 'first' ? 'first' : 'all',
    min_charge: rules?.min_charge ?? ''
  }
}

function amount(raw: Amount | undefined, limit: number): number | undefined {
  const text = String(raw ?? '').trim()
  if (!text) return undefined
  const value = Number(text)
  if (!Number.isFinite(value) || value < 0 || value > limit) throw new Error('number')
  return value
}

const splitValues = (text: string) => text.split(/[,，]/).map(item => item.trim()).filter(Boolean)

export function buildCondition(c: DraftCondition): PriceCondition {
  const { field, op } = c
  switch (field) {
    case 'context':
    case 'output': {
      const value = amount(c.value, 1e9)
      if (value === undefined || !Number.isInteger(value)) throw new Error('count')
      return { field, op, value }
    }
    case 'time':
      if (!c.from || !c.to || c.from === c.to) throw new Error('time')
      return { field, from: c.from, to: c.to }
    case 'date':
      if ((!c.from && !c.to) || (c.from && c.to && c.from > c.to)) throw new Error('date')
      return { field, ...(c.from ? { from: c.from } : {}), ...(c.to ? { to: c.to } : {}) }
    case 'weekday':
    case 'service_tier':
    case 'effort':
      if (!c.values.length) throw new Error('choice')
      return { field, values: [...c.values] }
  }
  const key = c.key.trim()
  if (!key) throw new Error('key')
  if (op === 'exists' || op === 'missing') return { field, op, key }
  if (comparisons[op]) {
    const value = Number(String(c.value).trim() || NaN)
    if (!Number.isFinite(value)) throw new Error('compare')
    return { field, op, key, value }
  }
  const values = splitValues(c.text)
  if (!values.length) throw new Error('value')
  return { field, op, key, values }
}

export function fromDraft(draft: RulesDraft): PriceRules {
  const checked = <T>(kind: RuleKind, index: number, build: () => T): T => {
    try {
      return build()
    } catch (error) {
      throw new RuleProblem(kind, index, (error as Error).message)
    }
  }
  const named = (name: string) => {
    if (!name.trim() || [...name.trim()].length > 40) throw new Error('name')
    return name.trim()
  }
  const tiers = draft.tiers.map((tier, index) => checked('tiers', index, () => {
    const name = named(tier.name)
    if (!tier.when.length) throw new Error('condition')
    const when = tier.when.map(buildCondition)
    const prices: Record<string, number> = {}
    for (const [key, raw] of Object.entries(tier.prices)) {
      const value = amount(raw, 1e9)
      if (value !== undefined) prices[key] = value
    }
    if (!Object.keys(prices).length) throw new Error('price')
    return { name, when, prices }
  }))
  const adjustments = draft.adjustments.map((rule, index) => checked('adjustments', index, () => {
    const name = named(rule.name)
    const when = rule.when.map(buildCondition)
    const multiplier = amount(rule.multiplier, 1000)
    const fee = amount(rule.fee, 1e9)
    if (multiplier === undefined && fee === undefined) throw new Error('effect')
    return {
      name, ...(when.length ? { when } : {}),
      ...(multiplier === undefined ? {} : { multiplier }), ...(fee === undefined ? {} : { fee })
    }
  }))
  const minCharge = checked('rules', 0, () => amount(draft.min_charge, 1e9))
  if (!tiers.length && !adjustments.length && minCharge === undefined) throw new RuleProblem('rules', 0, 'empty')
  return {
    ...(tiers.length ? { tiers } : {}), ...(adjustments.length ? { adjustments } : {}),
    ...(draft.combine === 'first' ? { combine: 'first' } : {}), ...(minCharge === undefined ? {} : { min_charge: minCharge })
  }
}

/** Finds a tier that an earlier one always covers. Only plain context tiers are certain. */
export function coveredBy(tiers: DraftTier[], index: number): DraftTier | undefined {
  const lower = (tier: DraftTier) => {
    const [only] = tier.when
    if (tier.when.length !== 1 || only.field !== 'context' || !['gt', 'gte'].includes(only.op) || String(only.value).trim() === '') return undefined
    return Number(only.value) + (only.op === 'gt' ? 1 : 0)
  }
  const own = tiers[index].when.map(item => item.field === 'context' && ['gt', 'gte'].includes(item.op) && String(item.value).trim() !== ''
    ? Number(item.value) + (item.op === 'gt' ? 1 : 0) : 0)
  const start = Math.max(0, ...own)
  if (!start) return undefined
  return tiers.slice(0, index).find(tier => (lower(tier) ?? Infinity) <= start)
}

export const templateNames = ['longContext', 'night', 'weekend', 'promotion', 'effort', 'fast', 'webSearch'] as const
export type TemplateName = typeof templateNames[number]

const day = (date: Date) => [date.getFullYear(), date.getMonth() + 1, date.getDate()].map(part => String(part).padStart(2, '0')).join('-')

/** Adds a ready-made rule. Prices start from the model's own ones. */
export function addTemplate(
  draft: RulesDraft, template: TemplateName, name: string, base: Partial<Record<RulePrice, Amount>>, now = new Date()
): DraftTier | DraftAdjustment {
  if (template === 'longContext') {
    const prices: DraftTier['prices'] = {}
    for (const key of basePrices) {
      const price = Number(base[key])
      if (price > 0) prices[key] = Number((price * (key === 'output' ? 1.5 : 2)).toPrecision(12))
    }
    const tier: DraftTier = { id: nextId(), name, when: [draftCondition('context', { op: 'gt', value: 200000 })], prices }
    draft.tiers.push(tier)
    return tier
  }
  const adjustment: DraftAdjustment = { id: nextId(), name, when: [], multiplier: '', fee: '' }
  switch (template) {
    case 'night':
      adjustment.when = [draftCondition('time', { from: '23:00', to: '08:00' })]
      adjustment.multiplier = 0.5
      break
    case 'weekend':
      adjustment.when = [draftCondition('weekday', { values: ['6', '0'] })]
      adjustment.multiplier = 0.8
      break
    case 'promotion':
      adjustment.when = [draftCondition('date', { from: day(now), to: day(new Date(now.getFullYear(), now.getMonth(), now.getDate() + 6)) })]
      adjustment.multiplier = 0.8
      break
    case 'effort':
      adjustment.when = [draftCondition('effort', { values: ['high', 'xhigh', 'max'] })]
      adjustment.multiplier = 1.5
      break
    case 'fast':
      adjustment.when = [draftCondition('service_tier', { values: ['priority'] })]
      adjustment.multiplier = 2
      break
    case 'webSearch':
      adjustment.when = [draftCondition('param', { key: 'tools.*.type', op: 'contains', values: ['web_search'] })]
      adjustment.fee = 0.01
      break
  }
  draft.adjustments.push(adjustment)
  return adjustment
}

export function addTier(draft: RulesDraft) {
  draft.tiers.push({ id: nextId(), name: '', when: [draftCondition('context')], prices: {} })
}
export function addAdjustment(draft: RulesDraft) {
  draft.adjustments.push({ id: nextId(), name: '', when: [], multiplier: '', fee: '' })
}

/** Fields whose value can set a multiplier. */
export const valueFields = ['header', 'param', 'service_tier', 'effort'] as const
export type ValueField = typeof valueFields[number]

/** Adds one adjustment per value. Users see the names, so a header stays out of them. */
export function addValueMultipliers(draft: RulesDraft, field: ValueField, key: string, rows: { value: string; multiplier: Amount }[]) {
  const named = field === 'header' || field === 'param'
  for (const { value, multiplier } of rows) {
    draft.adjustments.push({
      id: nextId(), name: [...value].slice(0, 40).join(''), when: [draftCondition(field, named ? { op: 'is', key, values: [value] } : { values: [value] })], multiplier, fee: ''
    })
  }
}
export function moveRule<T>(list: T[], index: number, step: number) {
  const to = index + step
  if (to < 0 || to >= list.length) return
  list.splice(to, 0, ...list.splice(index, 1))
}
