import type { AdminGroup } from '@/types'
import { changedFields, effectiveRate, priceFields, type PriceDraft, type PriceField } from './groupPrice'
import type { PricingRow } from './useGroupPricing'

export type Settlement = 'CNY' | 'USD'
export const units = { token: 'unitToken', image: 'unitImage', per_request: 'unitRequest', video: 'unitVideo' } as const

// Routine positive price edits stay one click. Changing the unit, removing
// prices, making a field free or including unseen groups deserves a second look.
export function needsReview(changes: PricingRow[], hidden: Set<number>) {
  if (changes.length !== 1) return changes.length > 1
  const { draft, group } = changes[0]
  if (hidden.has(group.id) || draft.mode === 'inherit') return true
  if (draft.mode !== draft.initial.mode && draft.initial.mode !== 'inherit') return true
  const fields = changedFields(draft)
  return !fields.length || fields.some(field => !Number(draft.values[field]))
}

export function reviewFields(draft: PriceDraft, side: PriceDraft['initial']) {
  if (draft.mode === draft.initial.mode) return changedFields(draft)
  return priceFields(side.mode).filter(field => side.values[field]?.trim())
}

export function amount(value: string | number, currency?: Settlement) {
  return currency ? `${currency} ${value}` : String(value)
}

export function previewRates(
  group: AdminGroup, side: PriceDraft['initial'], field: PriceField, currency?: Settlement,
) {
  const raw = side.values[field]?.trim()
  if (!raw || field === 'image_minimum_charge') return []
  const price = Number(raw)
  const rate = effectiveRate(group, side.mode)
  const rates = [{ rate, label: 'after' }]
  if ((field === 'image_input_price' || field === 'image_output_price') &&
      group.image_rate_independent && group.image_rate_multiplier !== rate) {
    rates[0].label = 'withoutOutput'
    rates.push({ rate: group.image_rate_multiplier, label: 'withOutput' })
  }
  return rates.flatMap(({rate, label}) => {
    const result = price * rate
    return Number.isFinite(result) ? [{ label, rate, value: amount(Number(result.toPrecision(10)), currency) }] : []
  })
}
