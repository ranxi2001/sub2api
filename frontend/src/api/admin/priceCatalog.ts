import { apiClient } from '../client'

export type PriceSource = 'builtin' | 'synced' | 'manual' | 'file'
export interface PriceCard {
  source: PriceSource
  litellm_provider: string
  input_cost_per_token: number
  output_cost_per_token: number
  cache_read_input_token_cost: number
  cache_creation_input_token_cost: number
  image_only?: boolean
  [field: string]: string | number | boolean | undefined
}
export interface PriceRow extends PriceCard {
  model: string
}
export interface CatalogChange {
  model: string
  kind: 'added' | 'changed' | 'removed'
  verification: 'matched' | 'different' | 'unverified'
  evidence: { url: string; status: string; price: PriceCard | null }[]
  conflict: boolean
  before: PriceCard | null
  after: PriceCard | null
}
export interface CatalogStatus {
  revision: number
  url: string
  minutes: number
  hash: string
  pending_hash: string
  checked_at: string | null
  applied_at: string | null
  result: string
}
export interface PriceCatalog {
  reference_urls: string[]
  reference_sources: { url: string; hash?: string; error?: string }[] | null
  status: CatalogStatus
  rows: PriceRow[]
  changes: CatalogChange[]
  managed: boolean
}
export interface PriceEdit {
  model: string
  provider: string
  input: number
  output: number
  read: number
  write: number
}
const path = '/admin/price-catalog'
export const priceCatalogAPI = {
  get: async () => (await apiClient.get<PriceCatalog>(path)).data,
  configure: (revision: number, url: string, minutes: number) =>
    apiClient.put(path + '/source', { revision, url, minutes }),
  edit: (revision: number, row: PriceEdit) => apiClient.put(path + '/model', { revision, ...row }),
  reset: (revision: number, model: string) =>
    apiClient.put(path + '/model', { revision, model, reset: true }),
  check: (revision: number) => apiClient.post(path + '/preview', { revision }, { timeout: 90000 }),
  apply: (revision: number, hash: string, replace: string[], reviewed: string[]) =>
    apiClient.post(path + '/apply', { revision, hash, replace, reviewed }),
}
