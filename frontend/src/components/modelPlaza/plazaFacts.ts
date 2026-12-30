import type { ModelFacts, ModelScore } from '@/api/modelPlaza'
import { tokenIntervals, offerMode, offerRate, type CatalogEntry, type PlazaOffer } from './plazaCatalog'

export const modalities = ['text', 'image', 'audio', 'video', 'file'] as const
export const abilities = ['reasoning', 'tools', 'structured_output', 'web_search', 'computer_use', 'prompt_caching'] as const
/** Lower bounds of the context filter, in tokens. */
export const contextSizes = [128_000, 200_000, 400_000, 1_000_000]

export function formatTokens(count: number): string {
  // Use the usual names: 1,048,576 and 1,050,000 are 1M, 131,072 is 128K and 128,000 is 128K too.
  if (count >= 1_000_000) return `${Math.floor(count / 100_000) / 10}M`
  if (count >= 1_000) return `${Math.round(count / (count % 8192 ? 1_000 : 1_024))}K`
  return String(count)
}

/** A shared link or an old bookmark can hold any text, so every value is checked against the page. */
export interface CatalogFilters {
  group: string
  vendor: string
  platform: string
  billing: string
  api: string
  input: string
  context: string
  tag: string
  /** All of them must be supported. */
  abilities: string[]
}
export type ChoiceFilter = Exclude<keyof CatalogFilters, 'abilities'>
export const choiceFilters: ChoiceFilter[] = ['group', 'vendor', 'platform', 'billing', 'api', 'input', 'context', 'tag']

export const emptyFilters = (): CatalogFilters => ({
  group: '', vendor: '', platform: '', billing: '', api: '', input: '', context: '', tag: '', abilities: []
})

/** Values of one offer or its model. The filter lists and the matching use the same source. */
export function filterValues(entry: CatalogEntry, offer: PlazaOffer, key: ChoiceFilter): string[] {
  switch (key) {
    case 'group': return [String(offer.group.id)]
    case 'platform': return [entry.platform]
    case 'vendor': return entry.vendor ? [entry.vendor] : []
    case 'billing': {
      const mode = offerMode(offer)
      return mode !== 'task' && offer.model.task_pricing?.length ? [mode, 'task'] : [mode]
    }
    case 'api': return offer.model.apis ?? []
    // Text input is not a distinction between models.
    case 'input': return (entry.facts?.input ?? []).filter(value => value !== 'text')
    case 'context': return contextSizes.filter(size => (entry.facts?.context_tokens ?? 0) >= size).map(String)
    case 'tag': return offer.model.profile?.tags ?? []
  }
}

export function countValues(entries: CatalogEntry[], key: ChoiceFilter): Map<string, number> {
  const counts = new Map<string, number>()
  for (const entry of entries) {
    for (const value of new Set(entry.offers.flatMap(offer => filterValues(entry, offer, key)))) {
      counts.set(value, (counts.get(value) ?? 0) + 1)
    }
  }
  return counts
}

export function countAbilities(entries: CatalogEntry[]): Map<string, number> {
  const counts = new Map<string, number>()
  for (const entry of entries) {
    for (const value of entry.facts?.capabilities ?? []) counts.set(value, (counts.get(value) ?? 0) + 1)
  }
  return counts
}

export function filterCatalog(entries: CatalogEntry[], filters: CatalogFilters, search: string, platformLabel: (id: string) => string): CatalogEntry[] {
  const query = search.trim().toLowerCase()
  const chosen = choiceFilters.filter(key => filters[key])
  const matches: CatalogEntry[] = []
  for (const entry of entries) {
    if (!filters.abilities.every(value => entry.facts?.capabilities?.includes(value))) continue
    const matchesModel = !query || [
      entry.name, entry.platform, platformLabel(entry.platform), entry.vendor ?? '',
      ...entry.offers.flatMap(({ model: { profile, provider } }) => [
        profile?.display_name ?? '', provider ?? '', ...(profile?.tags ?? []), ...(profile?.endpoints ?? [])
      ])
    ].some(value => value.toLowerCase().includes(query))
    const offers = entry.offers.filter(offer =>
      chosen.every(key => filterValues(entry, offer, key).includes(filters[key])) &&
      (matchesModel || offer.group.name.toLowerCase().includes(query)))
    if (offers.length) matches.push({ ...entry, offers })
  }
  return matches
}

export const sortGroups = [
  { id: 'general', values: ['default', 'popular', 'name', 'groups'] },
  { id: 'price', values: ['input-asc', 'input-desc', 'output-asc', 'output-desc', 'request-asc', 'request-desc'] },
  { id: 'model', values: ['context', 'intelligence', 'coding', 'agentic', 'speed'] },
  { id: 'measured', values: ['success', 'latency'] }
] as const
export type CatalogSort = typeof sortGroups[number]['values'][number]

/** What the customer pays at the first context tier, or null when it cannot be compared. */
export function offerPrice(offer: PlazaOffer, kind: 'input' | 'output' | 'request'): number | null {
  const mode = offerMode(offer)
  const { pricing } = offer.model
  if (!pricing || mode === 'expression' || mode === 'unknown') return null
  let price: number | null | undefined
  if (kind === 'request') {
    if (mode === 'token') return null
    price = pricing.intervals?.find(tier => tier.per_request_price != null)?.per_request_price ?? pricing.per_request_price
  } else {
    if (mode !== 'token') return null
    price = (tokenIntervals(offer.model)[0] ?? pricing)[kind === 'input' ? 'input_price' : 'output_price']
  }
  return price == null || !Number.isFinite(price) ? null : price * offerRate(offer)
}

export function bestScore(facts: ModelFacts | undefined, key: Exclude<keyof ModelScore, 'effort'>): number | null {
  const values = (facts?.scores ?? []).flatMap(score => score[key] ?? [])
  return values.length ? Math.max(...values) : null
}

function bestOffer(offers: PlazaOffer[], value: (offer: PlazaOffer) => number | null, lowest: boolean) {
  let best: { offer: PlazaOffer; value: number } | undefined
  for (const offer of offers) {
    const current = value(offer)
    if (current != null && (!best || (lowest ? current < best.value : current > best.value))) best = { offer, value: current }
  }
  return best
}

/**
 * Orders models and, for a price or a measured result, puts the group behind
 * that number first, so the card shows what the order is based on. Models
 * without the value keep their order at the end.
 */
export function sortCatalog(entries: CatalogEntry[], sort: CatalogSort): CatalogEntry[] {
  if (sort === 'default') return entries
  const byName = (a: CatalogEntry, b: CatalogEntry) => a.name.localeCompare(b.name, 'en', { numeric: true })
  if (sort === 'name') return [...entries].sort(byName)

  let descending = true
  let rank: (entry: CatalogEntry) => { value: number; offer?: PlazaOffer } | undefined
  const known = (value: number | null | undefined) => value == null ? undefined : { value }
  switch (sort) {
    case 'groups': rank = entry => known(entry.offers.length); break
    case 'popular':
      descending = false
      rank = entry => known(entry.popularity)
      break
    case 'context': rank = entry => known(entry.facts?.context_tokens); break
    case 'speed': rank = entry => known(bestScore(entry.facts, 'tokens_per_second')); break
    case 'intelligence':
    case 'coding':
    case 'agentic': rank = entry => known(bestScore(entry.facts, sort)); break
    case 'success': rank = entry => bestOffer(entry.offers, offer => offer.model.stats?.success_rate ?? null, false); break
    case 'latency':
      descending = false
      rank = entry => bestOffer(entry.offers, offer => offer.model.stats?.avg_ttft_ms ?? null, true)
      break
    default: {
      const [kind, direction] = sort.split('-') as ['input' | 'output' | 'request', string]
      descending = direction === 'desc'
      // Always quote the cheapest group: that is what a customer would choose.
      rank = entry => bestOffer(entry.offers, offer => offerPrice(offer, kind), true)
    }
  }
  return entries
    .map(entry => ({ entry, rank: rank(entry) }))
    .sort((a, b) => {
      if (!a.rank || !b.rank) return Number(!a.rank) - Number(!b.rank)
      return (descending ? b.rank.value - a.rank.value : a.rank.value - b.rank.value) || byName(a.entry, b.entry)
    })
    .map(({ entry, rank }) => {
      const first = rank?.offer
      return first && first !== entry.offers[0]
        ? { ...entry, offers: [first, ...entry.offers.filter(offer => offer !== first)] } : entry
    })
}
