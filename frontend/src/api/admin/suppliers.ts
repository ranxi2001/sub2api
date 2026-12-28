import api from '@/api/client'

export interface Supplier {
  id: number
  name: string
  contact_name: string
  contact_info: string
  settlement_note: string
  source: 'invite' | 'grant' | 'admin'
  default_settlement_rate: number | null
  status: 'active' | 'disabled'
}

export interface BoardAccount {
  account_id: number
  account_name: string
  supplier_id: number
  supplier_name: string
  platform: string
  status: string
  schedulable: boolean
  supplier_paused: boolean
  effective_rate: number | null
  pricing_status: string
  rate_source: string
  rate_accepted: boolean
  product_id: number | null
  reason?: string
}

export interface SupplierBoard {
  groups: { group_id: number; group_name: string; accounts: BoardAccount[] }[]
  unbound: BoardAccount[]
}

export interface SupplierSettings {
  rules: { platform: string; model_pattern: string; group_ids: number[] }[]
  overrides: Record<string, number[]>
}

export async function listSuppliers() {
  return (await api.get<{ items: Supplier[] }>('/admin/suppliers')).data.items
}

export async function getSupplier(id: number) {
  return (await api.get<Supplier>(`/admin/suppliers/${id}`)).data
}

export async function getSupplierBoard() {
  return (await api.get<SupplierBoard>('/admin/supplier-board')).data
}

export async function assignSupplierAccountProduct(accountId: number, productId: number) {
  await api.put(`/admin/supplier-accounts/${accountId}/product`, { product_id: productId })
}

export function supplyState(account: BoardAccount) {
  if (account.supplier_paused) return 'paused'
  return account.schedulable && account.status === 'active' ? 'supplying' : 'unscheduled'
}
