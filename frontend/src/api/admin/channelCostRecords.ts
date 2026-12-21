import { apiClient } from '../client'

export const CHANNEL_PAYMENT_METHODS = ['wechat', 'alipay', 'binance', 'okx'] as const
export type ChannelPaymentMethod = typeof CHANNEL_PAYMENT_METHODS[number]
export interface ChannelCostDraft {
  request_id: string
  amount: string
  currency: 'CNY' | 'USD'
  payment_method: ChannelPaymentMethod
  recharged_at: string
}
export interface ChannelCostRecord extends Omit<ChannelCostDraft, 'request_id'> {
  id: number
  channel_id: string
  channel_name: string
  created_at: string
}
export interface ChannelCostFilter { channel_id: string; payment_method: ChannelPaymentMethod | ''; page: number }
export interface ChannelCostPage {
  items: ChannelCostRecord[]
  channels: Array<{ id: string; name: string }>
  total: number
  page: number
  page_size: number
}
export async function listChannelCostRecords(filter: ChannelCostFilter, signal?: AbortSignal) {
  return (await apiClient.get<ChannelCostPage>('/admin/channel-costs', { params: { ...filter, page_size: 20 }, signal })).data
}
export async function createChannelCostRecord(channelId: string, draft: ChannelCostDraft) {
  return (await apiClient.post<ChannelCostRecord>('/admin/account-ops/groups/' + encodeURIComponent(channelId) + '/recharges', draft)).data
}

export interface ChannelRechargeTarget { id: string; name: string; platform_url: string }
export async function listChannelRechargeTargets(signal?: AbortSignal) {
  return (await apiClient.get<{items: ChannelRechargeTarget[]}>('/admin/channel-costs/targets', { signal })).data.items
}
