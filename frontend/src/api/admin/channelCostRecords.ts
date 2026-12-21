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
  channel_id: number
  channel_name: string
  created_at: string
}
export interface ChannelCostFilter { channel_id: number; payment_method: ChannelPaymentMethod | ''; page: number }
export interface ChannelCostPage {
  items: ChannelCostRecord[]
  channels: Array<{ id: number; name: string }>
  total: number
  page: number
  page_size: number
}
export async function listChannelCostRecords(filter: ChannelCostFilter, signal?: AbortSignal) {
  return (await apiClient.get<ChannelCostPage>('/admin/channel-costs', { params: { ...filter, page_size: 20 }, signal })).data
}
export async function createChannelCostRecord(channelId: number, draft: ChannelCostDraft) {
  return (await apiClient.post<ChannelCostRecord>('/admin/upstream-channels/' + channelId + '/recharges', draft)).data
}
