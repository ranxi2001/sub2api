import type { ModelFacts, ModelPlazaGroup, ModelPlazaResponse, PlazaModel, PlazaTimePricingPeriod } from '@/api/modelPlaza'
import type { UserPricingInterval } from '@/api/channels'
import type { BillingMode } from '@/constants/channel'
import { formatPlazaNativePrice, formatPlazaPrice, type PlazaCurrency, type PlazaPriceDisplay } from '@/utils/plazaCurrency'
import type { PriceAdjustment } from '@/utils/priceRules'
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
  /** Maker of the model. The platform only says which accounts serve it. */
  vendor?: string
  facts?: ModelFacts
  /** Position by recent requests, starting at zero. */
  popularity?: number
}

// The group can be composite. Preserve the model's own platform and exact API ID.
export function buildCatalog(
  groups: ModelPlazaGroup[], extra: Pick<ModelPlazaResponse, 'facts' | 'popular'> = {}
): CatalogEntry[] {
  const entries = new Map<string, CatalogEntry>()
  const ranks = new Map(extra.popular?.map((model, index) => [JSON.stringify([model.platform, model.name]), index]))
  for (const group of groups) {
    for (const model of group.models) {
      if (model.profile?.status === 'hidden') continue
      const { name, platform } = model
      const key = JSON.stringify([platform, name])
      let entry = entries.get(key)
      if (!entry) {
        const facts = extra.facts?.[name]
        entry = { key, name, platform, offers: [], facts, vendor: facts?.vendor || model.provider, popularity: ranks.get(key) }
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
  expression: 'modelPlaza.catalog.rulePricing',
  task: 'modelPlaza.taskPricing.title',
  unknown: 'modelPlaza.detail.noPricing'
}

/** "Per second" and so on for a custom interface, else the usual name of the mode. */
export const billingLabel = (mode: keyof typeof billingLabels, model: PlazaModel) =>
  mode === 'per_request' && model.price_unit ? 'modelPlaza.table.billedPer.' + model.price_unit : billingLabels[mode]

export const tokenPriceColumns = [
  { label: 'modelPlaza.table.input', field: 'input_price' },
  { label: 'modelPlaza.table.output', field: 'output_price' },
  { label: 'modelPlaza.catalog.cacheRead', field: 'cache_read_price' },
  { label: 'modelPlaza.catalog.cacheWrite', field: 'cache_write_price' }
] as const

// Match the channel price editor. A resolved OpenAI interval may also
// contain an inherited 1h price, which is not a separate OpenAI write tier.
export function catalogCacheWrites(
  platform: string, pricing: Pick<UserPricingInterval, 'cache_write_price' | 'cache_write_1h_price' | 'cache_write_12h_price'> | null, rates?: PlazaModel['token_rates']
) {
  // Explicit catalog rates can describe any combination of durations, including none.
  if (rates) {
    const writes = [
      { duration: '', price: pricing?.cache_write_price },
      { duration: '5m', price: rates.write_5m },
      { duration: '30m', price: rates.write_30m },
      { duration: '1h', price: rates.write_1h },
      { duration: '12h', price: rates.write_12h }
    ].filter(write => write.price != null)
    return writes.length ? writes : [{ duration: '', price: null }]
  }
  const openAI = platform === 'openai'
  const writes = [
    { duration: openAI ? '30m' : '5m', price: pricing?.cache_write_price },
    { duration: openAI ? '12h' : '1h', price: openAI ? pricing?.cache_write_12h_price : pricing?.cache_write_1h_price }
  ].filter(write => write.price != null)
  return writes.length ? writes : [{ duration: '', price: null }]
}

export function offerMode({ model }: PlazaOffer): BillingMode | 'expression' | 'task' | 'unknown' {
  if (model.tariff_mode === 'expression') return 'expression'
  const mode = model.pricing?.billing_mode
  if (mode === 'token' || mode === 'image' || mode === 'video' || mode === 'per_request') return mode
  return model.task_pricing?.length ? 'task' : 'unknown'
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

/**
 * 档位标签:优先后端/管理员给出的 tier_label,否则按区间生成统一形态——
 * 有上限为「≤上限」,末档为「>下限」;档位升序排列,相邻的 ≤100K / ≤200K 即表示 (100K,200K]。
 */
export function tierLabel(iv: UserPricingInterval): string {
  if (iv.tier_label) return iv.tier_label
  const { min_tokens: min, max_tokens: max } = iv
  return max == null ? `>${formatTokenCount(min)}` : `≤${formatTokenCount(max)}`
}

function formatTokenCount(n: number): string {
  if (n >= 1_000_000) return `${trimZero(n / 1_000_000)}M`
  if (n >= 1_000) return `${trimZero(n / 1_000)}K`
  return String(n)
}

function trimZero(n: number): string {
  return String(Math.round(n * 100) / 100)
}

/** token 模式的阶梯定价(内联进输入/输出/缓存列)。 */
export function tokenIntervals(m: PlazaModel): UserPricingInterval[] {
  return [...(m.pricing?.intervals ?? [])].sort((a, b) => a.min_tokens - b.min_tokens).map(iv => resolveIntervalPrices(iv, m.pricing!))
}

export function plazaClock(time: string): string {
  return time.replace(/^(\d{2}:\d{2}):00$/, '$1')
}

/** "0.5×", "+$0.01" or both. With a translator the fee says that it is per request. */
export function adjustmentEffect(
  rule: PriceAdjustment, display?: PlazaPriceDisplay, t?: (key: string, values: Record<string, unknown>) => string,
  rate = 1, native?: PlazaCurrency
): string {
  const parts: string[] = []
  if (rule.multiplier != null) parts.push(`${rule.multiplier}×`)
  if (rule.fee != null) {
    const amount = native ? formatPlazaNativePrice(rule.fee, 1, native) : formatPlazaPrice(rule.fee * rate, 1, 'credit', display)
    parts.push(t ? t('modelPlaza.rules.perRequest', { amount }) : `+${amount}`)
  }
  return parts.join(' ')
}

export interface CatalogPrice {
  label: string
  lines: { value: string; qualifier?: string }[]
  suffix?: string
  extraRate?: boolean
  generated?: string
}

// Keep one group and one context tier throughout a quote. A duration is a
// pricing condition, not a range between unrelated cache write prices.
export function summarizeOffer(
  offer: PlazaOffer, scale: number, display?: PlazaPriceDisplay, tierIndex = 0, period?: PlazaTimePricingPeriod
): CatalogPrice[] {
  if (offerMode(offer) === 'unknown' || offerMode(offer) === 'expression') return []
  const factor = period?.multiplier ?? 1
  const imageRate = offer.group.image_rate_independent ? Math.max(0, offer.group.image_rate_multiplier ?? 1) * factor : undefined
  return summarizePricing(offer.model, offerRate(offer) * factor, scale, display, tierIndex, undefined, imageRate)
}

// List and detail should attribute measured performance to the same quoted group.
export function featuredOffer(offers: PlazaOffer[], scale: number, display?: PlazaPriceDisplay) {
  return offers.find(offer => offer.model.expression_pricing || offer.model.task_pricing?.length || summarizeOffer(offer, scale, display).length) ?? offers[0]
}

// The default card uses the same units and formatting, with a rate of one.
export function summarizePricing(
  model: PlazaModel, rate: number, scale: number, display?: PlazaPriceDisplay, tierIndex = 0, native?: PlazaCurrency, imageRate?: number
): CatalogPrice[] {
  const { pricing } = model
  if (!pricing || model.tariff_mode === 'expression') return []
  const unit = pricing.billing_mode === 'token' ? scale : 1
  const line = (price: number | null | undefined, qualifier?: string) =>
    price == null || !Number.isFinite(price) ? [] : [{
      value: native ? formatPlazaNativePrice(price, unit, native) : formatPlazaPrice(price * rate, unit, 'credit', display), qualifier
    }]

  if (pricing.billing_mode !== 'token') {
    const tiers = (pricing.intervals ?? []).flatMap(iv => line(iv.per_request_price, tierLabel(iv)))
    const lines = tiers.length ? tiers : line(pricing.per_request_price)
    const label = pricing.billing_mode === 'video' ? 'perUnitSecond'
      : pricing.billing_mode === 'image' ? 'perUnitImage' : 'perUnitRequest'
    const suffix = 'modelPlaza.table.' + (model.price_unit ? 'perUnits.' + model.price_unit : label)
    return lines.length ? [{ label: 'modelPlaza.catalog.standard', lines, suffix }] : []
  }

  const tiers = tokenIntervals(model)
  const row = tiers[tierIndex] ?? tiers[0] ?? pricing
  const prices = tokenPriceColumns.map(({ label, field }) => ({
    label,
    lines: field === 'cache_write_price'
      ? catalogCacheWrites(model.platform, row, model.token_rates).flatMap(write => line(write.price, write.duration))
      : line(row[field])
  }))
  const result: CatalogPrice[] = prices.some(price => price.lines.length) ? prices : []
  // Media and storage are independent of the four text columns. A configured
  // zero is still an offer and must not send the customer to a different group.
  for (const [label, value] of [
    ['imageTokenInput', pricing.image_input_price],
    ['imageTokenCached', model.token_rates?.image_cached],
    ['imageTokenOutput', pricing.image_output_price],
    ['audioTokenInput', model.token_rates?.audio_input],
    ['audioTokenCached', model.token_rates?.audio_cached],
    ['audioTokenOutput', model.token_rates?.audio_output],
    ['storageTokenHour', model.token_rates?.storage_per_hour]
  ] as const) {
    if (value == null || !Number.isFinite(value)) continue
    // The gateway splits image input/output from the ordinary rate only
    // when images were produced. Cache reads keep the ordinary rate.
    const split = label === 'imageTokenInput' || label === 'imageTokenOutput'
    const generated = split && imageRate != null && imageRate !== rate && value !== 0
      ? formatPlazaPrice(value * imageRate, unit, 'credit', display) : undefined
    result.push({ label: 'modelPlaza.catalog.' + label, extraRate: true, lines: line(value), generated })
  }
  return result
}
