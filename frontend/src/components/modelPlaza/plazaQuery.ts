import { choiceFilters, emptyFilters, sortGroups, type CatalogFilters, type CatalogSort } from './plazaFacts'

/** Everything that a shared plaza link restores. Prices and names are never part of it. */
export interface PlazaState {
  search: string
  filters: CatalogFilters
  sort: CatalogSort
  unit: '1K' | '1M'
  view: 'grid' | 'table'
  model: string
  tab: string
}
export type PlazaQuery = Record<string, string>

export const plazaTabs = ['prices', 'usage', 'status'] as const
export type PlazaTab = typeof plazaTabs[number]

const sorts = sortGroups.flatMap(group => [...group.values]) as CatalogSort[]
const text = (value: unknown) => {
  const first = Array.isArray(value) ? value[0] : value
  return typeof first === 'string' ? first.slice(0, 256) : ''
}

export function parsePlazaQuery(query: Record<string, unknown>): PlazaState {
  const filters = emptyFilters()
  for (const key of choiceFilters) filters[key] = text(query[key])
  filters.abilities = [...new Set(text(query.can).split(',').filter(Boolean))]
  const sort = text(query.sort) as CatalogSort
  const tab = text(query.tab)
  return {
    search: text(query.q),
    filters,
    sort: sorts.includes(sort) ? sort : 'default',
    unit: text(query.unit) === '1K' ? '1K' : '1M',
    view: text(query.view) === 'table' ? 'table' : 'grid',
    model: text(query.model),
    // Links shared before the merge still open the same model.
    tab: tab === 'facts' ? 'prices' : tab
  }
}

/** Defaults are left out to keep the address short. */
export function buildPlazaQuery(state: PlazaState): PlazaQuery {
  const query: PlazaQuery = {}
  const set = (key: string, value: string, fallback = '') => { if (value && value !== fallback) query[key] = value }
  set('q', state.search.trim())
  for (const key of choiceFilters) set(key, state.filters[key])
  set('can', state.filters.abilities.join(','))
  set('sort', state.sort, 'default')
  set('unit', state.unit, '1M')
  set('view', state.view, 'grid')
  set('model', state.model)
  if (state.model) set('tab', state.tab, 'prices')
  return query
}

/** Names of this page's own parameters, so others in the address survive. */
export const plazaQueryKeys = ['q', ...choiceFilters, 'can', 'sort', 'unit', 'view', 'model', 'tab']

/** The platform never contains a slash, a model ID can. */
export const modelLink = (entry: { platform: string; name: string }) => `${entry.platform}/${entry.name}`

/** The standalone page works for everyone, signed in or not. */
export function plazaShareUrl(query: PlazaQuery, location: { origin: string; pathname: string }): string {
  const params = new URLSearchParams(query).toString()
  return location.origin + location.pathname + (params ? '?' + params : '')
}
