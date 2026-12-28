import api from './client'
import type { Account, Proxy } from '@/types'
import type { adminAPI } from './admin'

export interface SupplyTerms {
  declared_rate: number
  supply_allow_distillation_group: boolean
  supply_forbid_distillation: boolean
  supply_forbid_coding_annotation: boolean
  review_status?: string
}

export function supplyTerms(account?: Partial<SupplyTerms>): SupplyTerms {
  return {
    declared_rate: account?.declared_rate ?? 1,
    supply_allow_distillation_group: account?.supply_allow_distillation_group ?? false,
    supply_forbid_distillation: account?.supply_forbid_distillation ?? false,
    supply_forbid_coding_annotation: account?.supply_forbid_coding_annotation ?? false,
    review_status: account?.review_status
  }
}

function payload(fields: object, terms: SupplyTerms) {
  return Object.fromEntries(Object.entries({ ...fields, ...terms }).filter(([key]) =>
    !/^(group_|rate_multiplier|upstream_|provider_|confirm_|review_status)/.test(key)))
}

const base = '/supplier/accounts'
const list: typeof adminAPI.accounts.list = async (page, page_size, filters, options) =>
  (await api.get(base, { params: { page, page_size, ...filters }, signal: options?.signal })).data

export const supplierAccounts = {
  list,
  proxies: async (): Promise<Proxy[]> => (await api.get('/supplier/account-proxies')).data.items,
  detail: async (id: number): Promise<Account> => (await api.get(`${base}/${id}`)).data,
  create: async (fields: object, terms: SupplyTerms): Promise<Account> =>
    (await api.post(`${base}/full`, payload(fields, terms))).data,
  update: async (account: Account, fields: object, terms: SupplyTerms): Promise<Account> =>
    (await api.patch(`${base}/${account.id}`, payload({ platform: account.platform, type: account.type, ...fields }, terms))).data,
  remove: (id: number) => api.delete(`${base}/${id}`),
  acceptRate: (account: {id: number; rate_version: number}) => api.post(`${base}/${account.id}/accept-rate`, { rate_version: account.rate_version }),
  acceptAllRates: (accounts: {id: number; rate_version: number}[]) => api.post(`${base}/accept-rates`, { offers: accounts.map(({id, rate_version}) => ({id, rate_version})) }),
  async schedule(id: number, schedulable: boolean) {
    await api.put(`${base}/${id}`, { schedulable })
    return { schedulable }
  }
}
