import { apiClient } from '../client'

export interface ChannelCostOption { key: string; name: string; accounts: number }
export interface ChannelCostDraft {
  request_id: string
  channel_key: string
  amount: string
  currency: 'CNY' | 'USD'
  recharged_at: string
}
export interface ChannelCostRecord extends Omit<ChannelCostDraft, 'request_id'> {
  id: number
  channel_name: string
  created_at: string
}
export interface ChannelCostPage { items: ChannelCostRecord[]; total: number; page: number; page_size: number }

export async function listChannelCostOptions(signal?: AbortSignal) {
  return (await apiClient.get<{ items: ChannelCostOption[] }>('/admin/profit-operations/cost-channels', { signal })).data.items
}
export async function listChannelCostRecords(page: number, signal?: AbortSignal) {
  return (await apiClient.get<ChannelCostPage>('/admin/profit-operations/cost-records', { params: { page, page_size: 20 }, signal })).data
}
export async function createChannelCostRecord(draft: ChannelCostDraft) {
  return (await apiClient.post<ChannelCostRecord>('/admin/profit-operations/cost-records', draft)).data
}
