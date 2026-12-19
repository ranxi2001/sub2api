import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import type { UserPricingInterval } from '@/api/channels'
import type { BillingMode } from '@/constants/channel'
import { formatPlazaPrice, type PlazaPriceDisplay } from '@/utils/plazaCurrency'
import { resolveIntervalPrices } from '@/utils/pricing'

export interface PlazaOffer {
  group: ModelPlazaGroup
  model: PlazaModel
}

export interface CatalogEntry {
  key: string
  name: string
  platform: string
  offers: PlazaOffer[]
}

// The group can be composite. Preserve the model's own platform and exact API ID.
export function buildCatalog(groups: ModelPlazaGroup[]): CatalogEntry[] {
  const entries = new Map<string, CatalogEntry>()
  for (const group of groups) {
    for (const model of group.models) {
      const { name, platform } = model
      const key = JSON.stringify([platform, name])
      let entry = entries.get(key)
      if (!entry) {
        entry = { key, name, platform, offers: [] }
        entries.set(key, entry)
      }
      entry.offers.push({ group, model })
    }
  }
  return [...entries.values()]
}

export const billingLabels = {
  token: 'modelPlaza.catalog.token',
  image: 'modelPlaza.table.perImage',
  video: 'modelPlaza.table.perSecond',
  per_request: 'modelPlaza.table.perRequest',
  unknown: 'modelPlaza.detail.noPricing'
}

export const tokenPriceColumns = [
  { label: 'modelPlaza.table.input', field: 'input_price' },
  { label: 'modelPlaza.table.output', field: 'output_price' },
  { label: 'modelPlaza.catalog.cacheRead', field: 'cache_read_price' },
  { label: 'modelPlaza.catalog.cacheWrite', field: 'cache_write_price' }
] as const

// Match the channel price editor. A resolved OpenAI interval may also
// contain an inherited 1h price, which is not a separate OpenAI write tier.
export function catalogCacheWrites(platform: string, pricing: PlazaModel['pricing'] | UserPricingInterval) {
  const openAI = platform === 'openai'
  const writes = [
    { duration: openAI ? '30m' : '5m', price: pricing?.cache_write_price },
    { duration: openAI ? '12h' : '1h', price: openAI ? pricing?.cache_write_12h_price : pricing?.cache_write_1h_price }
  ].filter(write => write.price != null)
  return writes.length ? writes : [{ duration: '', price: null }]
}

export function offerMode({ model }: PlazaOffer): BillingMode | 'unknown' {
  const mode = model.pricing?.billing_mode
  return mode === 'token' || mode === 'image' || mode === 'video' || mode === 'per_request' ? mode : 'unknown'
}

export function offerRate({ group, model }: PlazaOffer): number {
  if (model.pricing?.billing_mode === 'image' && group.image_rate_independent) {
    return group.image_rate_multiplier ?? 1
  }
  if (model.pricing?.billing_mode === 'video' && group.video_rate_independent) {
    return Math.max(0, group.video_rate_multiplier ?? 1)
  }
  return group.user_rate_multiplier ?? group.rate_multiplier
}

// One named group, standard hours. Never synthesize an input/output pair from
// different groups or infer the cheapest offer from group multipliers.
export function summarizeOffer(offer: PlazaOffer, scale: number, display?: PlazaPriceDisplay) {
  const { pricing } = offer.model
  if (!pricing || offerMode(offer) === 'unknown') return []
  const rate = offerRate(offer)
  const range = (prices: (number | null | undefined)[], unit: number) => {
    const values = prices.filter((p): p is number => p != null && Number.isFinite(p))
    if (!values.length) return null
    const format = (p: number) => formatPlazaPrice(p * rate, unit, 'credit', display)
    const min = format(Math.min(...values))
    const max = format(Math.max(...values))
    return min === max ? min : `${min}–${max}`
  }
  if (pricing.billing_mode !== 'token') {
    const tiers = (pricing.intervals ?? []).map(iv => iv.per_request_price).filter(p => p != null)
    const label = pricing.billing_mode === 'video' ? 'perUnitSecond'
      : pricing.billing_mode === 'image' ? 'perUnitImage' : 'perUnitRequest'
    const value = range(tiers.length ? tiers : [pricing.per_request_price], 1)
    return value == null ? [] : [{ label: 'modelPlaza.catalog.standard', value, suffix: 'modelPlaza.table.' + label }]
  }

  const rows = pricing.intervals?.length
    ? pricing.intervals.map(iv => resolveIntervalPrices(iv, pricing)) : [pricing]
  // Summarize all supported write durations across the resolved context tiers.
  const prices = tokenPriceColumns.map(({ label, field }) => ({
    label,
    value: range(field === 'cache_write_price'
      ? rows.flatMap(row => catalogCacheWrites(offer.model.platform, row).map(write => write.price))
      : rows.map(row => row[field]), scale),
    suffix: ''
  }))
  return prices.some(price => price.value != null) ? prices : []
}

export interface CatalogFilters {
  platform: string
  billing: string
  group: string
  rate: string
}
