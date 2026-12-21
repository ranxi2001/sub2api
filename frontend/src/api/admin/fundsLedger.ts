import { apiClient } from '../client'
import type { UserRechargeRecord } from './userRecharges'
import type { ChannelCostRecord } from './channelCostRecords'

export interface FundsLedgerQuery {
  from: string
  until: string
  income_page: number
  cost_page: number
  page_size: number
}
export interface FundsLedgerSummary {
  income: string
  cost: string
  profit: string
  margin: string | null
  complete: boolean
  unknown_income: number
  book_value_income: number
  refunded_orders: number
}
export interface FundsLedgerSnapshot {
  from: string
  until: string
  queried_at: string
  currency: 'CNY'
  summary: FundsLedgerSummary
  income: { items: Array<UserRechargeRecord & { included: boolean }>; total: number; page: number; page_size: number }
  costs: { items: ChannelCostRecord[]; total: number; page: number; page_size: number }
  unlinked_legacy_card_orders: number
}
export async function readFundsLedger(query: FundsLedgerQuery, signal?: AbortSignal) {
  return (await apiClient.get<FundsLedgerSnapshot>('/admin/funds-ledger', { params: query, signal, timeout: 15_000 })).data
}
