import { apiClient } from '../client'
import type { PriceCondition } from '@/utils/priceRules'
import type { TaskPriceProfile, TaskPriceReading } from './taskPrices'

export type CustomApiUnit = 'second' | 'minute' | 'image' | 'video' | 'character' | 'other'

export interface CustomApiCall {
  method: string
  path: string
  body?: unknown
}
export interface CustomApiUsage {
  kind: 'request' | 'units' | 'tokens'
  response_path?: string
  request_path?: string
  default?: number
  /** For the quantity in the answer. */
  divide?: number
  /** For the quantity in the request. */
  request_divide?: number
  unit?: CustomApiUnit
  input_path?: string
  cached_path?: string
  output_path?: string
}
/** An upstream interface that the administrator describes. */
export interface CustomApi {
  id: string
  name: string
  disabled?: boolean
  note?: string
  auth: { in: 'bearer' | 'header' | 'query' | 'none'; name?: string; prefix?: string }
  headers?: { name: string; value: string }[]
  submit: CustomApiCall
  model_param?: string
  model?: string
  async: boolean
  query?: CustomApiCall
  others?: CustomApiCall[]
  response: { task_id?: string; status?: string; succeeded?: string[]; failed?: string[]; result?: string; error?: string }
  usage: CustomApiUsage
  usage_profiles?: { models: string[]; usage: CustomApiUsage }[]
  task_prices?: TaskPriceProfile[]
}
export type CustomApiState = 'running' | 'succeeded' | 'failed' | 'settled' | 'unmeasured' | 'expired'
export interface CustomApiMeter {
  kind: CustomApiUsage['kind'] | 'formula'
  unit?: CustomApiUnit
  units?: number
  input?: number
  cached?: number
  output?: number
  task_price?: TaskPriceReading
  estimate_retained?: boolean
}
export interface CustomApiCheck {
  api: CustomApi
  request?: unknown
  /** A pasted answer. Without it the upstream is called. */
  response?: unknown
  account_id?: number
  path?: string
  task_id?: string
  parts?: Record<string, string>
}
export interface CustomApiReading {
  task_id?: string
  status?: string
  state: CustomApiState
  result?: string
  error?: string
  meter: CustomApiMeter
  model?: string
  /** Null when the model has no price. */
  price: number | null
  currency?: string
  rule?: string
  http_status?: number
  answer?: string
  millis?: number
  parts?: Record<string, string>
}
export interface CustomApiTask {
  id: number
  api: string
  task_id: string
  user?: string
  user_id: number
  account_id: number
  model: string
  state: CustomApiState
  error?: string
  created_at: string
  finished_at?: string
  meter: CustomApiMeter
  result?: string
}
export interface CustomApiAccount {
  id: number
  name: string
  status: string
  base_url: string
  apis: string[]
  /** Gets no ordinary requests. */
  only: boolean
}

export type RewriteTarget = 'param' | 'header'
export type RewriteAction = 'set' | 'default' | 'remove' | 'rename' | 'append'
export interface RewriteChange {
  target: RewriteTarget
  action: RewriteAction
  key: string
  value?: unknown
  to?: string
}
export interface RewriteRule {
  name: string
  disabled?: boolean
  models?: string[]
  hosts?: string[]
  accounts?: number[]
  groups?: number[]
  when?: PriceCondition[]
  changes: RewriteChange[]
}
export interface RewritePreviewRequest {
  rules: RewriteRule[]
  headers?: Record<string, string>
  body?: unknown
  host?: string
  account?: number
  group?: number
}
export interface RewritePreview {
  matched: string[]
  headers: Record<string, string>
  body?: unknown
}

/** A list with its revision. An outdated revision cannot be saved. */
export interface Revised<T> {
  revision: string
  items: T[]
}

const unwrap = async <T>(request: Promise<{ data: T }>) => (await request).data

export const customUpstreamAPI = {
  apis: () => unwrap(apiClient.get<Revised<CustomApi>>('/admin/custom-apis')),
  saveApis: (list: Revised<CustomApi>) => unwrap(apiClient.put<Revised<CustomApi>>('/admin/custom-apis', list)),
  read: (check: CustomApiCheck) => unwrap(apiClient.post<CustomApiReading>('/admin/custom-apis/read', check)),
  // The gateway waits up to three minutes for the upstream.
  test: (check: CustomApiCheck) => unwrap(apiClient.post<CustomApiReading>('/admin/custom-apis/test', check, { timeout: 200_000 })),
  tasks: (api: string) => unwrap(apiClient.get<CustomApiTask[]>('/admin/custom-apis/tasks', { params: { api } })),
  accounts: () => unwrap(apiClient.get<CustomApiAccount[]>('/admin/custom-apis/accounts')),
  changeAccount: (change: { api: string; account_id: number; enabled: boolean; only: boolean }) =>
    unwrap(apiClient.put<CustomApiAccount>('/admin/custom-apis/accounts', change)),
  rewrites: () => unwrap(apiClient.get<Revised<RewriteRule>>('/admin/request-rewrites')),
  saveRewrites: (list: Revised<RewriteRule>) => unwrap(apiClient.put<Revised<RewriteRule>>('/admin/request-rewrites', list)),
  previewRewrites: (request: RewritePreviewRequest) => unwrap(apiClient.post<RewritePreview>('/admin/request-rewrites/preview', request))
}
