import type { PlazaBillingSettlement, PlazaModel } from '@/api/modelPlaza'
import type { UserPricingInterval } from '@/api/channels'
import { resolveIntervalPrices } from '@/utils/pricing'
import { plazaComparableOfficial } from './plazaCurrency'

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

function baseTier(intervals?: UserPricingInterval[] | null) {
  return intervals?.reduce<UserPricingInterval | undefined>((lowest, tier) =>
    !lowest || tier.min_tokens < lowest.min_tokens ? tier : lowest, undefined)
}

/** Long-context adjustments do not count as model-specific base pricing. */
export function plazaPriceMultipliers(model: PlazaModel, settlement?: PlazaBillingSettlement): PlazaPriceMultiplier[] {
  const paid = model.pricing
  const reference = model.official_pricing
  if (!paid || !reference || (paid.billing_mode && paid.billing_mode !== 'token') ||
      model.long_context_basis === 'marginal') return []

  const tier = baseTier(paid.intervals)
  const paidBase = tier ? resolveIntervalPrices(tier, paid) : paid
  const referenceBase = baseTier(reference.intervals) ?? reference

  return priceFields.flatMap(field => {
    const actual = paidBase[field]
    const baseline = plazaComparableOfficial(referenceBase[field], reference.currency, settlement)
    if (actual == null || baseline == null || !Number.isFinite(actual) ||
        !Number.isFinite(baseline) || actual < 0 || baseline <= 0) return []
    const ratio = actual / baseline
    if (!Number.isFinite(ratio) || Math.abs(ratio - 1) < 1e-12) return []
    return [{ field, min: ratio, max: ratio }]
  })
}
