import { apiClient } from '../client'
import type { ModelFacts } from '../modelPlaza'
import type { ChannelTimePricing } from './channels'
import type { PriceRules } from '@/utils/priceRules'
import type { CustomApiUnit } from './customUpstream'
import type { BillingCurrency } from './settlementSettings'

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
  mode: 'token' | 'per_request' | 'expression' | 'rules'
  per_request?: number
  /** What per_request pays for, when it is not one request. */
  unit?: CustomApiUnit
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
  /** Optional time-of-day multiplier shared by every tariff mode. */
  time_pricing?: ChannelTimePricing
  rules?: PriceRules
}
export interface PriceCard {
  /** Automatic specifications of a catalog row, without the profile's own values. */
  facts?: ModelFacts
  profile?: PriceProfile
  tariff?: PriceTariff
  source: PriceSource
  currency?: BillingCurrency
  domestic?: string
  litellm_provider: string
  input_cost_per_token: number
  output_cost_per_token: number
  cache_read_input_token_cost: number
  cache_creation_input_token_cost: number
  image_only?: boolean
  [field: string]: string | number | boolean | PriceProfile | PriceTariff | ChannelTimePricing | ModelFacts | undefined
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
  currency?: BillingCurrency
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
export interface PriceQuoteRow {
  context: number
  output: number
  amount: number
  matched?: string[]
}
export interface PriceQuoteStep {
  kind: 'tier' | 'multiplier' | 'fee' | 'min_charge'
  name?: string
  value?: number
  /** Total after this step. */
  amount: number
}
export interface PriceQuote {
  amount: number
  base: number
  storage?: number
  currency: 'USD' | 'CNY'
  source_amount?: number
  source_currency?: 'USD' | 'CNY'
  matched?: string[]
  steps?: PriceQuoteStep[]
  compare?: PriceQuoteRow[]
  /** The visual rules written as one expression. */
  expression?: string
}
export interface PriceQuoteRequest extends PriceEdit {
  usage: Record<string, number>
  at?: string
  storage_token_hours?: number
  service_tier?: string
  effort?: string
  /** A request body, for rules about its parameters. */
  request?: unknown
  headers?: Record<string, string>
  compare?: boolean
}
export interface BenchmarkSourceMeta {
  name: string
  url: string
  version: string
  updated: string
}
export type BenchmarkSourceKind = '' | 'artificial_analysis' | 'custom_json'
export interface BenchmarkSyncStatus {
  revision: number
  source_kind: BenchmarkSourceKind
  url: string
  has_api_key: boolean
  check_minutes: number
  using_bundled: boolean
  active_source: BenchmarkSourceMeta
  model_count: number
  bundled_count: number
  snapshot_hash: string
  last_checked_at: string | null
  last_synced_at: string | null
  last_result: string
  presets: Record<string, string>
}
export interface BenchmarkConfigurePayload {
  revision: number
  source_kind: BenchmarkSourceKind
  url: string
  api_key?: string
  clear_api_key?: boolean
  check_minutes: number
  reset_to_bundled?: boolean
}
const path = '/admin/price-catalog'
export const priceCatalogAPI = {
  quote: async (row: PriceQuoteRequest) =>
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
  getBenchmarks: async () =>
    (await apiClient.get<BenchmarkSyncStatus>(path + '/benchmarks')).data,
  configureBenchmarks: async (payload: BenchmarkConfigurePayload) =>
    (await apiClient.put<BenchmarkSyncStatus>(path + '/benchmarks', payload)).data,
  syncBenchmarks: async (revision: number) =>
    (await apiClient.post<BenchmarkSyncStatus>(path + '/benchmarks/sync', { revision }, { timeout: 90000 })).data,
}
