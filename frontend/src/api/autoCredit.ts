import { apiClient } from './client'

export interface UserAutoCreditEntry {
  id: number
  amount: string
  status: 'pending' | 'settled'
  created_at: string
  settled_at: string | null
}

export interface UserAutoCreditState {
  enabled: boolean
  outstanding: string
  entries: UserAutoCreditEntry[]
  has_more: boolean
  next_before_id: number
}

export async function getMyAutoCredit(beforeId = 0): Promise<UserAutoCreditState> {
  const { data } = await apiClient.get<UserAutoCreditState>('/user/auto-credit', {
    params: { before_id: beforeId }
  })
  return data
}
