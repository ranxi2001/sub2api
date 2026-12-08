import type { AccountListItem, AdminGroup, PaginatedResponse, UpdateGroupRequest } from '@/types'
import type { Channel, ChannelModelPricing } from '@/api/admin/channels'

export type MediaKind = 'image' | 'video'
export type MediaFilter = 'all' | MediaKind

// Classification is an administrative view. It must never change the stored
// protocol platform, endpoint capabilities, scheduler eligibility or billing.
export function modelMediaKinds(models: string[]): MediaKind[] {
  const kinds = new Set<MediaKind>()
  for (const model of models) {
    if (/(^|\/)(gpt-image|dall-e|imagen|seedream|gemini-.*image|grok-imagine-(image|edit)|flux|midjourney|mj[-_])/i.test(model)) kinds.add('image')
    if (/(^|\/)(seedance|doubao-seedance|veo[-.]|kling[-_]|wan[23]|happywan|minimax-h[23]|grok-imagine-video|sora[-_])/i.test(model)) kinds.add('video')
  }
  return [...kinds]
}

export function accountMediaKinds(account: AccountListItem): MediaKind[] {
  const credentials = account.credentials ?? {}
  const mapping = credentials.model_mapping
  const models = mapping && typeof mapping === 'object' && !Array.isArray(mapping)
    ? [...Object.keys(mapping), ...Object.values(mapping).filter((v): v is string => typeof v === 'string')]
    : []
  const kinds = new Set(modelMediaKinds(models))
  const capabilities = Array.isArray(credentials.openai_capabilities) ? credentials.openai_capabilities : []
  if (capabilities.some(c => ['videos', 'seedance', 'minimax_h3'].includes(String(c)))) kinds.add('video')
  if (account.platform === 'grok') { kinds.add('image'); kinds.add('video') }
  const declared = account.extra?.media_generation_kind
  if (declared === 'image' || declared === 'video') kinds.add(declared)
  if (declared === 'both') { kinds.add('image'); kinds.add('video') }
  return [...kinds]
}

export function pricingMediaKind(pricing: ChannelModelPricing): MediaKind[] {
  if (pricing.billing_mode === 'image') return ['image']
  if (pricing.billing_mode === 'video') return ['video']
  return modelMediaKinds(pricing.models)
}

export function groupMediaKinds(group: AdminGroup, accounts: AccountListItem[] = [], channels: Channel[] = []): MediaKind[] {
  const kinds = new Set<MediaKind>()
  for (const pricing of group.model_pricing ?? []) pricingMediaKind(pricing).forEach(k => kinds.add(k))
  if (Object.keys(group.video_model_prices ?? {}).length || [group.video_price_480p, group.video_price_720p, group.video_price_1080p].some(p => p != null)) kinds.add('video')
  if ([group.image_price_1k, group.image_price_2k, group.image_price_4k].some(p => p != null)) kinds.add('image')
  for (const account of accounts) {
    if (account.group_ids?.includes(group.id)) accountMediaKinds(account).forEach(k => kinds.add(k))
  }
  for (const channel of channels) {
    if (channel.group_ids.includes(group.id)) channel.model_pricing.forEach(p => pricingMediaKind(p).forEach(k => kinds.add(k)))
  }
  // An empty newly created media group still needs to be configurable here.
  if (!kinds.size && group.allow_image_generation) { kinds.add('image'); kinds.add('video') }
  return [...kinds]
}

export interface MediaPriceRow {
  key: string
  source: 'group' | 'channel'
  sourceId: number
  sourceName: string
  model: string
  kind: MediaKind
  mode: string
  tier: string
  price: number | null
  ruleIndex?: number
  intervalIndex?: number
  flatField?: 'image_price_1k' | 'image_price_2k' | 'image_price_4k' | 'video_price_480p' | 'video_price_720p' | 'video_price_1080p'
  videoMap?: boolean
}

export function mediaPriceRows(groups: AdminGroup[], channels: Channel[]): MediaPriceRow[] {
  const rows: MediaPriceRow[] = []
  const append = (source: 'group' | 'channel', sourceId: number, sourceName: string, rules: ChannelModelPricing[]) => {
    rules.forEach((rule, index) => {
      const kinds = pricingMediaKind(rule)
      if (!kinds.length) return
      // Token pricing requires the full editor; never label it per-image/second.
      const tiers = rule.intervals?.length ? rule.intervals : [{ tier_label: '', per_request_price: rule.per_request_price }]
      tiers.forEach((tier, tierIndex) => rule.models.forEach((model, modelIndex) => rows.push({
        key: `${source}-${sourceId}-${index}-${tierIndex}-${modelIndex}`,
        source, sourceId, sourceName, model, kind: kinds[0], mode: rule.billing_mode,
        tier: tier.tier_label, price: tier.per_request_price, ruleIndex: index,
        intervalIndex: rule.intervals?.length ? tierIndex : undefined
      })))
    })
  }
  groups.forEach(group => {
    append('group', group.id, group.name, group.model_pricing ?? [])
    for (const [model, tiers] of Object.entries(group.video_model_prices ?? {})) {
      for (const [tier, price] of Object.entries(tiers)) rows.push({
        key: `video-map-${group.id}-${model}-${tier}`, source: 'group', sourceId: group.id,
        sourceName: group.name, model, tier, price, kind: 'video',
        mode: tier.startsWith('request_') ? 'per_request' : 'video', videoMap: true
      })
    }
    for (const [kind, tiers] of [
      ['image', { '1K': group.image_price_1k, '2K': group.image_price_2k, '4K': group.image_price_4k }],
      ['video', { '480p': group.video_price_480p, '720p': group.video_price_720p, '1080p': group.video_price_1080p }]
    ] as const) {
      for (const [tier, price] of Object.entries(tiers)) if (price != null) rows.push({
        key: `flat-${kind}-${group.id}-${tier}`, source: 'group', sourceId: group.id,
        sourceName: group.name, model: '*', tier, price, kind, mode: kind === 'image' ? 'image' : 'video',
        flatField: `${kind}_price_${tier.toLowerCase()}` as MediaPriceRow['flatField']
      })
    }
  })
  channels.forEach(channel => append('channel', channel.id, channel.name, channel.model_pricing))
  return rows
}

export function mediaPricePatch(source: AdminGroup | Channel, row: MediaPriceRow, price: number): Pick<UpdateGroupRequest, 'model_pricing' | 'video_model_prices' | 'image_price_1k' | 'image_price_2k' | 'image_price_4k' | 'video_price_480p' | 'video_price_720p' | 'video_price_1080p'> {
  if (!Number.isFinite(price) || price < 0) throw new Error('Invalid price')
  if (!['image', 'video', 'per_request'].includes(row.mode)) throw new Error('Use the token pricing editor')
  if (row.flatField) return { [row.flatField]: price }
  if (row.videoMap && 'video_model_prices' in source) {
    const prices = JSON.parse(JSON.stringify(source.video_model_prices ?? {}))
    if (!Object.prototype.hasOwnProperty.call(prices[row.model] ?? {}, row.tier)) throw new Error('Pricing changed')
    prices[row.model][row.tier] = price
    return { video_model_prices: prices }
  }
  const rules: ChannelModelPricing[] = JSON.parse(JSON.stringify(source.model_pricing))
  const rule = row.ruleIndex === undefined ? undefined : rules[row.ruleIndex]
  if (!rule || !rule.models.includes(row.model) || rule.billing_mode !== row.mode) throw new Error('Pricing changed')
  if (row.intervalIndex !== undefined) {
    const interval = rule.intervals[row.intervalIndex]
    if (!interval || interval.tier_label !== row.tier) throw new Error('Pricing changed')
    interval.per_request_price = price
  } else {
    rule.per_request_price = price
  }
  return { model_pricing: rules }
}

/** Fetch all pages before classifying; filtering just page one hides accounts. */
export async function collectMediaInventoryPages<T extends { id: number }>(
  fetchPage: (page: number) => Promise<Pick<PaginatedResponse<T>, 'items' | 'total'>>,
  signal: AbortSignal,
  maxPages = 100
): Promise<T[]> {
  const rows = new Map<number, T>()
  for (let page = 1; page <= maxPages; page++) {
    if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
    const result = await fetchPage(page)
    if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
    if (!Array.isArray(result.items) || !Number.isSafeInteger(result.total) || result.total < 0) throw new Error('Invalid inventory response')
    const previousCount = rows.size
    result.items.forEach(row => rows.set(row.id, row))
    if (rows.size === result.total) return [...rows.values()]
    if (rows.size > result.total || rows.size === previousCount) throw new Error('Incomplete inventory response')
  }
  throw new Error('Inventory exceeds the page limit')
}
