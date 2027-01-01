import type { PriceRow } from '@/api/admin/priceCatalog'
import { rateLabels } from '../priceRules/rulesDraft'
import { baseKeys, type CatalogPriceDraft, type EditorSection } from './useCatalogPriceDraft'
import type { CatalogProfileDraft } from './useCatalogProfileDraft'

export type { EditorSection }
export type Snapshot = ReturnType<typeof snapshot>
export type Carry = Partial<Snapshot>
export type Recovery = [row: PriceRow | undefined, section: EditorSection, carry: Carry]
export type Choice = 'local' | 'latest'
type Translate = (key: string) => string

// EditPriceCatalog normalizes the model ID before looking up the current card.
export function existingModel(rows: PriceRow[] | undefined, model: string) {
  const id = model.trim().toLowerCase()
  return id ? rows?.find(row => row.model.toLowerCase() === id) : undefined
}

// Keep the raw form, including blank prices and invalid inputs. A save payload
// would discard disabled fields and could fail validation while taking a snapshot.
export function snapshot(price: CatalogPriceDraft, info: CatalogProfileDraft) {
  return {
    prices: {
      form: { ...price.form }, currency: price.currency.value, tariffEnabled: price.tariffEnabled.value,
      mode: price.mode.value, timezone: price.timezone.value, expression: price.expression.value,
      amounts: { ...price.amounts }, priceUnit: price.priceUnit.value,
      timePricingEnabled: price.timePricingEnabled.value, timePricing: cloneTimePricing(price.timePricing.value),
      rules: cloneRules(price.rules.value),
    },
    profile: {
      enabled: info.profileEnabled.value, fields: { ...info.profile }, tags: info.profileTags.value,
      endpoints: info.profileEndpoints.value, limits: { ...info.limits },
      choices: { input: [...info.choices.input], output: [...info.choices.output], capabilities: [...info.choices.capabilities] },
    },
  }
}

function cloneRules(rules: CatalogPriceDraft['rules']['value']) {
  return JSON.parse(JSON.stringify(rules)) as typeof rules
}

function cloneTimePricing(value: CatalogPriceDraft['timePricing']['value']) {
  return JSON.parse(JSON.stringify(value)) as typeof value
}

// A newly mounted editor owns the latest baseline. Only restore the chosen
// sections on top, so profile-only edits never synthesize a price override.
export function restore(price: CatalogPriceDraft, info: CatalogProfileDraft, carry?: Carry) {
  if (carry?.prices) {
    const saved = carry.prices
    Object.assign(price.form, saved.form, { model: price.form.model || saved.form.model })
    Object.assign(price.amounts, saved.amounts)
    price.currency.value = saved.currency
    price.tariffEnabled.value = saved.tariffEnabled
    price.mode.value = saved.mode
    price.timezone.value = saved.timezone
    price.expression.value = saved.expression
    price.priceUnit.value = saved.priceUnit
    if (typeof saved.timePricingEnabled === 'boolean') price.timePricingEnabled.value = saved.timePricingEnabled
    if (saved.timePricing) price.timePricing.value = saved.timePricing
    price.rules.value = saved.rules
  }
  if (carry?.profile) {
    const saved = carry.profile
    info.profileEnabled.value = saved.enabled
    Object.assign(info.profile, saved.fields)
    info.profileTags.value = saved.tags
    info.profileEndpoints.value = saved.endpoints
    Object.assign(info.limits, saved.limits)
    Object.assign(info.choices, saved.choices)
  }
}

type Value = string | number | undefined
function priceFields(s: Snapshot['prices'], p: Translate) {
  const modes = { token: 'tokenMode', per_request: 'requestMode', expression: 'expressionMode', rules: 'rulesMode' }
  const fields: Record<string, Value> = {
    provider: s.form.provider,
    'editorWorkspace.sourceCurrency': s.currency,
    tariffMode: s.tariffEnabled ? p(modes[s.mode]) : p('editorWorkspace.baseRates'),
  }
  for (const key of baseKeys) fields[key] = s.form[key]
  if (!s.tariffEnabled) return fields
  for (const key of Object.keys(rateLabels) as (keyof typeof rateLabels)[]) {
    if (s.mode === 'per_request' ? key === 'per_request' : key !== 'per_request' || s.mode === 'rules') {
      fields[rateLabels[key]] = s.amounts[key]
    }
  }
  if (s.mode === 'per_request' || s.mode === 'rules') fields.priceUnit = s.priceUnit || p('requestUnit')
  if (s.mode === 'expression' || s.mode === 'rules') fields.timeZone = s.timezone
  if (s.mode === 'expression') fields.expression = s.expression
  if (s.timePricingEnabled) fields.timePricing = JSON.stringify(s.timePricing)
  // IDs are transient Vue keys, allocated afresh even for identical rules.
  if (s.mode === 'rules') fields.rulesMode = JSON.stringify(s.rules, (key, value) => key === 'id' ? undefined : value, 2)
  return fields
}

function profileFields(s: Snapshot['profile'], p: Translate): Record<string, Value> {
  const statuses = { active: 'profileActive', preview: 'profilePreview', hidden: 'profileHidden' }
  if (!s.enabled) return { profileStatus: p('factsAuto') }
  return {
    profileStatus: p(statuses[s.fields.status]), displayName: s.fields.display_name, displayProvider: s.fields.provider,
    icon: s.fields.icon, description: s.fields.description, tags: s.tags, endpoints: s.endpoints,
    contextTokens: s.limits.context_tokens, maxOutputTokens: s.limits.max_output_tokens,
    inputTypes: s.choices.input.join(', '), outputTypes: s.choices.output.join(', '), capabilities: s.choices.capabilities.join(', '),
  }
}

export function compareSection(key: keyof Snapshot, base: Snapshot, local: Snapshot, latest: Snapshot, p: Translate) {
  const fields = (s: Snapshot) => key === 'prices' ? priceFields(s.prices, p) : profileFields(s.profile, p)
  const original = fields(base)
  const mine = fields(local)
  const current = fields(latest)
  const names = new Set([...Object.keys(original), ...Object.keys(mine), ...Object.keys(current)])
  const changed = (left: Value, right: Value) => String(left ?? '') !== String(right ?? '')
  const differences = [...names].filter(name => changed(mine[name], current[name]))
  const touched = (values: typeof original) => [...names].some(name => changed(original[name], values[name]))
  return {
    key, localChanged: touched(mine), latestChanged: touched(current),
    fields: differences.map(name => ({ name, local: mine[name], latest: current[name] })),
  }
}
