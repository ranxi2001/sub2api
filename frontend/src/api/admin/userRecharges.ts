import { apiClient } from '../client'

export const USER_RECHARGE_METHODS = ['binance_pay', 'okx_pay', 'bepusdt', 'easypay', 'alipay', 'wxpay', 'stripe', 'airwallex', 'unknown'] as const
export const USER_RECHARGE_SOURCES = ['payment', 'card_auto', 'redeem', 'admin'] as const
export interface UserRechargeRecord {
  id: string
  user_id: number
  user_account: string
  user_name: string
  source: typeof USER_RECHARGE_SOURCES[number]
  kind: 'balance' | 'subscription'
  amount: string | null
  currency: string | null
  amount_basis: 'paid' | 'order_amount' | 'credited'
  credited_amount: string | null
  method: typeof USER_RECHARGE_METHODS[number]
  method_detail: string
  status: string
  refund_amount: string | null
  refund_currency: string | null
  recharged_at: string
}
export interface UserRechargeQuery {
  from: string
  until: string
  search: string
  source: string
  method: string
  page: number
  page_size: number
}
export interface UserRechargePage {
  items: UserRechargeRecord[]
  total: number
  page: number
  page_size: number
  queried_at: string
  unlinked_legacy_card_orders: number
}
export async function listUserRecharges(query: UserRechargeQuery, signal?: AbortSignal) {
  return (await apiClient.get<UserRechargePage>('/admin/user-recharges', { params: query, signal, timeout: 12_000 })).data
}
