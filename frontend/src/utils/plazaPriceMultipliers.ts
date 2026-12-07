import type { PlazaModel } from '@/api/modelPlaza'
import type { UserPricingInterval } from '@/api/channels'
import { resolveIntervalPrices } from '@/utils/pricing'

const priceFields = [
  'input_price', 'output_price', 'cache_read_price', 'cache_write_price',
  'cache_write_1h_price', 'cache_write_12h_price'
] as const

export type PlazaPriceField = typeof priceFields[number]
export interface PlazaPriceMultiplier {
  field: PlazaPriceField
  min: number
  max: number
}

/** Compare the two unconverted base price schedules, before group/personal rates.
 * Split at BOTH schedules' boundaries: comparing tiers by array index can invent
 * a multiplier when one schedule has additional context tiers.
 */
export function plazaPriceMultipliers(model: PlazaModel): PlazaPriceMultiplier[] {
  const paid = model.pricing
  const reference = model.official_pricing
  if (!paid || !reference || (paid.billing_mode && paid.billing_mode !== 'token') ||
      model.long_context_basis === 'marginal') return []

  const paidTiers = (paid.intervals ?? []).map(iv => resolveIntervalPrices(iv, paid))
  const referenceTiers = reference.intervals ?? []
  const boundaries = [...new Set([0, ...[...paidTiers, ...referenceTiers]
    .flatMap(iv => [iv.min_tokens, iv.max_tokens])
    .filter((n): n is number => n != null && Number.isFinite(n) && n >= 0)])].sort((a, b) => a - b)
  const tierAt = (tiers: UserPricingInterval[], start: number) => tiers.find(iv =>
    iv.min_tokens <= start && (iv.max_tokens == null || iv.max_tokens > start))

  return priceFields.flatMap(field => {
    const ratios: number[] = []
    for (const start of boundaries) {
      const paidTier = tierAt(paidTiers, start)
      const referenceTier = tierAt(referenceTiers, start)
      // A gap is not a free tier or evidence of a configured price.
      if ((paidTiers.length && !paidTier) || (referenceTiers.length && !referenceTier)) continue
      const actual = (paidTier ?? paid)[field]
      const baseline = (referenceTier ?? reference)[field]
      if (actual == null || baseline == null || !Number.isFinite(actual) ||
          !Number.isFinite(baseline) || actual < 0 || baseline <= 0) continue
      const ratio = actual / baseline
      if (Number.isFinite(ratio)) ratios.push(ratio)
    }
    if (!ratios.length || ratios.every(r => Math.abs(r - 1) < 0.0001)) return []
    return [{ field, min: Math.min(...ratios), max: Math.max(...ratios) }]
  })
}
