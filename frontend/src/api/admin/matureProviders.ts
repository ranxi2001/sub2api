import api from '@/api/client'

export interface ProviderMetrics {
  balance: number | null
  today_spend: number | null
  total_spend: number | null
  total_recharge: number | null
  currency: string
}
export interface MatureProvider {
  /** Shared by every account under this login; null means unlimited. */
  max_concurrency: number | null
  refresh_interval_seconds: number
  id: number
  revision: number
  name: string
  site_type: 'sub2api' | 'newapi'
  base_url: string
  notes: string
  cost_multiplier: number | null
  low_balance_threshold: number | null
  suppress_low_balance_alert: boolean
  status: 'unknown' | 'connected' | 'disconnected'
  metrics: ProviderMetrics
  observed_at: string | null
  updated_at: string
  auth_mode: 'token' | 'password' | 'key_probe'
  account: string
  user_id: string
  has_credential: boolean
  last_error?: string
}
export interface ProviderInput {
  /** 0 removes the limit; omitting it keeps the saved one. */
  max_concurrency?: number
  refresh_interval_seconds?: number
  name: string
  site_type: 'sub2api' | 'newapi'
  base_url: string
  notes: string
  cost_multiplier: number | null
  low_balance_threshold: number | null
  suppress_low_balance_alert: boolean
  auth_mode: 'token' | 'password' | 'key_probe'
  account: string
  user_id: string
  access_token?: string
  refresh_token?: string
  password?: string
  revision?: number
}
export interface ProviderPage { items: MatureProvider[]; total: number; page: number; page_size: number }
export const listProviders = async (params: { search: string; status: string; page: number; page_size: number }, signal?: AbortSignal) =>
  (await api.get<ProviderPage>('/admin/providers', { params, signal })).data
export const saveProvider = async (id: number | null, input: ProviderInput) =>
  (id == null ? await api.post<MatureProvider>('/admin/providers', input) : await api.put<MatureProvider>(`/admin/providers/${id}`, input)).data
export const refreshProvider = async (p: MatureProvider) =>
  (await api.post<MatureProvider>(`/admin/providers/${p.id}/refresh`, { revision: p.revision })).data
export const deleteProvider = async (p: MatureProvider) =>
  (await api.delete(`/admin/providers/${p.id}`, { data: { revision: p.revision, confirm: true } })).data

export interface ProviderMember {
  id: number
  name: string
  platform: string
  status: string
  schedulable: boolean
  concurrency: number
  in_use: number
  key_id?: string
  remote_group?: string
}
/** in_use is null when the counter could not be read. */
export interface ProviderUsage { provider_id: number; in_use: number | null; accounts: ProviderMember[] }
export interface ProviderKey {
  id: string
  name: string
  group_name: string
  group_platform?: string
  group_multiplier: number | null
  available: boolean
}
export interface AddProviderAccountsInput {
  platform: string
  group_ids: number[]
  items: { name: string; key_id?: string; api_key?: string; concurrency: number }[]
}
export interface AddProviderAccountResult {
  index: number
  status: 'created' | 'linked' | 'member' | 'failed'
  account_id?: number
  reason?: string
  message?: string
}

/** The saved settings as an update request; secrets stay on the server. */
export const providerInput = (p: MatureProvider): ProviderInput => ({
  max_concurrency: p.max_concurrency ?? 0,
  refresh_interval_seconds: p.refresh_interval_seconds || 0,
  name: p.name,
  site_type: p.site_type,
  base_url: p.base_url,
  notes: p.notes,
  cost_multiplier: p.cost_multiplier,
  low_balance_threshold: p.low_balance_threshold,
  suppress_low_balance_alert: p.suppress_low_balance_alert ?? false,
  auth_mode: p.auth_mode || 'token',
  account: p.account || '',
  user_id: p.user_id || '',
  revision: p.revision
})
export const getProvider = async (id: number) => (await api.get<MatureProvider>(`/admin/providers/${id}`)).data
export const getProviderUsage = async (ids: number[], signal?: AbortSignal) =>
  (await api.get<{ items: ProviderUsage[] }>('/admin/providers/usage', { params: { ids: ids.join(',') }, signal })).data.items
export const listProviderKeys = async (id: number, signal?: AbortSignal) =>
  (await api.get<{ keys: ProviderKey[] }>(`/admin/providers/${id}/keys`, { signal })).data.keys
export const addProviderAccounts = async (id: number, input: AddProviderAccountsInput) =>
  (await api.post<{ items: AddProviderAccountResult[] }>(`/admin/providers/${id}/accounts`, input, { headers: { 'Idempotency-Key': crypto.randomUUID() }, timeout: 130_000 })).data.items
export const removeProviderAccount = async (id: number, accountID: number) =>
  (await api.delete(`/admin/providers/${id}/accounts/${accountID}`)).data
