import { describe, expect, it } from 'vitest'
import type { ModelFacts, ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import { buildCatalog } from '../plazaCatalog'
import { bestScore, emptyFilters, filterCatalog, formatTokens, offerPrice, sortCatalog, type CatalogFilters } from '../plazaFacts'
import { buildPlazaQuery, modelLink, parsePlazaQuery, plazaShareUrl } from '../plazaQuery'

function model(name: string, input: number | null, extra: Partial<PlazaModel> = {}): PlazaModel {
  return {
    name, platform: 'openai', official_pricing: null,
    pricing: {
      billing_mode: 'token', input_price: input, output_price: input == null ? null : input * 4, cache_read_price: null, cache_write_price: null,
      image_input_price: null, image_output_price: null, per_request_price: null, intervals: []
    },
    ...extra
  }
}
const perUse = (name: string, price: number) => {
  const m = model(name, null)
  return { ...m, pricing: { ...m.pricing!, billing_mode: 'image' as const, per_request_price: price } }
}
function group(id: number, rate: number, models: PlazaModel[], extra: Partial<ModelPlazaGroup> = {}): ModelPlazaGroup {
  return {
    id, name: `G${id}`, description: '', platform: 'openai', subscription_type: 'standard', rate_multiplier: rate,
    peak_rate_enabled: false, peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: false,
    image_rate_independent: false, image_rate_multiplier: 1, video_rate_independent: false, video_rate_multiplier: 1,
    long_context_pricing_enabled: true, models, ...extra
  }
}
const facts: Record<string, ModelFacts> = {
  big: { vendor: 'Acme', context_tokens: 1_050_000, input: ['text', 'image'], capabilities: ['tools', 'reasoning'], scores: [{ effort: 'low', intelligence: 40 }, { effort: 'max', intelligence: 57 }] },
  small: { vendor: 'Acme', context_tokens: 128_000, input: ['text'], capabilities: ['tools'], scores: [{ intelligence: 50, tokens_per_second: 90 }] }
}
const names = (list: { name: string }[]) => list.map(item => item.name)
const catalog = () => buildCatalog([
  group(1, 1, [model('big', 5), model('small', 1), perUse('picture', 0.2), model('plain', 3)]),
  group(2, 0.1, [model('big', 5, { apis: ['chat'], stats: { success_rate: 99, avg_ttft_ms: 900, avg_latency_ms: null } })])
], { facts, popular: [{ platform: 'openai', name: 'small' }, { platform: 'openai', name: 'gone' }, { platform: 'openai', name: 'big' }] })

describe('plaza filters', () => {
  const only = (filters: Partial<CatalogFilters>, search = '') =>
    names(filterCatalog(catalog(), { ...emptyFilters(), ...filters }, search, id => id))

  it('matches vendor, context, input and API, and requires every chosen ability', () => {
    expect(only({ vendor: 'Acme' })).toEqual(['big', 'small'])
    expect(only({ context: '400000' })).toEqual(['big'])
    expect(only({ input: 'image' })).toEqual(['big'])
    expect(only({ abilities: ['tools'] })).toEqual(['big', 'small'])
    expect(only({ abilities: ['tools', 'reasoning'] })).toEqual(['big'])
    expect(only({ api: 'chat' })).toEqual(['big'])
    expect(only({}, 'acme')).toEqual(['big', 'small'])
    // One offer has to satisfy all choices about offers.
    expect(only({ group: '1', api: 'chat' })).toEqual([])
    expect(filterCatalog(catalog(), { ...emptyFilters(), api: 'chat' }, '', id => id)[0].offers.map(o => o.group.id)).toEqual([2])
  })
})

describe('plaza order', () => {
  it('sorts by what the cheapest group charges and shows that group first', () => {
    const cheap = sortCatalog(catalog(), 'input-asc')
    expect(names(cheap)).toEqual(['big', 'small', 'plain', 'picture'])
    expect(cheap[0].offers.map(offer => offer.group.id)).toEqual([2, 1])
    expect(names(sortCatalog(catalog(), 'input-desc'))).toEqual(['plain', 'small', 'big', 'picture'])
    expect(names(sortCatalog(catalog(), 'request-asc'))[0]).toBe('picture')
  })

  it('ranks known values first and leaves the source list unchanged', () => {
    const source = catalog()
    const before = names(source)
    expect(names(sortCatalog(source, 'context')).slice(0, 2)).toEqual(['big', 'small'])
    expect(names(sortCatalog(source, 'intelligence')).slice(0, 2)).toEqual(['big', 'small'])
    expect(names(sortCatalog(source, 'speed'))[0]).toBe('small')
    expect(names(sortCatalog(source, 'popular')).slice(0, 2)).toEqual(['small', 'big'])
    expect(names(sortCatalog(source, 'name'))).toEqual(['big', 'picture', 'plain', 'small'])
    expect(sortCatalog(source, 'latency')[0].offers[0].group.id).toBe(2)
    expect(names(source)).toEqual(before)
    expect(source[0].offers[0].group.id).toBe(1)
  })

  it('applies independent media rates and never compares unlike or unknown prices', () => {
    const [entry] = buildCatalog([group(1, 9, [perUse('p', 0.2)], { image_rate_independent: true, image_rate_multiplier: 2 })])
    expect(offerPrice(entry.offers[0], 'request')).toBeCloseTo(0.4)
    expect(offerPrice(entry.offers[0], 'input')).toBeNull()
    const [rule] = buildCatalog([group(1, 1, [model('r', 1, { tariff_mode: 'expression' })])])
    expect(offerPrice(rule.offers[0], 'input')).toBeNull()
    const [free] = buildCatalog([group(1, 0, [model('f', 1)])])
    expect(offerPrice(free.offers[0], 'input')).toBe(0)
    expect(bestScore(facts.big, 'coding')).toBeNull()
  })

  it('writes token counts the way they are sold', () => {
    expect([1_048_576, 1_050_000, 1_500_000, 262_144, 131_072, 128_000, 272_000, 8191, 512].map(formatTokens))
      .toEqual(['1M', '1M', '1.5M', '256K', '128K', '128K', '272K', '8K', '512'])
  })
})

describe('plaza links', () => {
  it('restores everything that it writes and leaves defaults out', () => {
    expect(buildPlazaQuery(parsePlazaQuery({}))).toEqual({})
    const query = { q: 'gpt 5', group: '7', vendor: 'Z AI', can: 'tools,reasoning', sort: 'input-asc', unit: '1K', view: 'table', model: 'openai/a/b', tab: 'usage' }
    expect(buildPlazaQuery(parsePlazaQuery(query))).toEqual(query)
    expect(new URL(plazaShareUrl(query, { origin: 'https://x.test', pathname: '/model-plaza' })).searchParams.get('model')).toBe('openai/a/b')
    expect(plazaShareUrl({}, { origin: 'https://x.test', pathname: '/model-plaza' })).toBe('https://x.test/model-plaza')
    expect(modelLink({ platform: 'openai', name: 'a/b' })).toBe('openai/a/b')
  })

  it('ignores damaged values', () => {
    const state = parsePlazaQuery({ sort: 'constructor', unit: '9', view: ['table', 'x'], q: null, can: ',,tools,tools', model: { a: 1 } })
    expect(state).toMatchObject({ sort: 'default', unit: '1M', view: 'table', search: '', model: '' })
    expect(state.filters.abilities).toEqual(['tools'])
  })
})
