import { apiClient } from '../client'
import type { ModelFacts } from '../modelPlaza'

export type PriceSource = 'builtin' | 'synced' | 'manual' | 'file'
export interface PriceProfile {
  provider?: string
  display_name?: string
  icon?: string
  tags?: string[]
  endpoints?: string[]
  status?: 'active' | 'preview' | 'hidden'
  description?: string
  /** Specifications. A missing value keeps the automatic one. */
  context_tokens?: number
  max_output_tokens?: number
  input?: string[]
  output?: string[]
  capabilities?: string[]
}
export interface PriceTariff {
  mode: 'token' | 'per_request' | 'expression'
  per_request?: number
  write_5m?: number
  write_30m?: number
  write_12h?: number
  write_1h?: number
  image_input?: number
  image_cached?: number
  image_output?: number
  audio_input?: number
  audio_cached?: number
  audio_output?: number
  storage_per_hour?: number
  timezone?: string
  expression?: string
}
export interface PriceCard {
  /** Automatic specifications of a catalog row, without the profile's own values. */
  facts?: ModelFacts
  profile?: PriceProfile
  tariff?: PriceTariff
  source: PriceSource
  domestic?: string
  litellm_provider: string
  input_cost_per_token: number
  output_cost_per_token: number
  cache_read_input_token_cost: number
  cache_creation_input_token_cost: number
  image_only?: boolean
  [field: string]: string | number | boolean | PriceProfile | PriceTariff | ModelFacts | undefined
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
  clear_profile?: boolean
  clear_tariff?: boolean
  profile?: PriceProfile
  tariff?: PriceTariff
  model: string
  provider: string
  input: number
  output: number
  read: number
  write: number
}
export type PriceProfileEdit = {
  model: string
  profile_only: true
  profile?: PriceProfile
  clear_profile?: boolean
}
export type PriceQuote = { amount: number; base: number; storage?: number; currency: 'USD' | 'CNY' }
const path = '/admin/price-catalog'
export const priceCatalogAPI = {
  quote: async (row: PriceEdit & { usage: Record<string, number>; at?: string; storage_token_hours?: number }) =>
    (await apiClient.post<PriceQuote>(path + '/quote', row)).data,
  get: async () => (await apiClient.get<PriceCatalog>(path)).data,
  configure: (revision: number, url: string, minutes: number) =>
    apiClient.put(path + '/source', { revision, url, minutes }),
  edit: (revision: number, row: PriceEdit | PriceProfileEdit) => apiClient.put(path + '/model', { revision, ...row }),
  reset: (revision: number, model: string) =>
    apiClient.put(path + '/model', { revision, model, reset: true }),
  check: (revision: number) => apiClient.post(path + '/preview', { revision }, { timeout: 90000 }),
  apply: (revision: number, hash: string, selections: Record<string, string>) =>
    apiClient.post(path + '/apply', { revision, hash, selections }),
}
