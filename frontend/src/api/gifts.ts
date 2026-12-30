import { apiClient } from '@/api/client'

export interface GiftRow {
  id: number
  user_id: number
  batch_id?: string
  actor_id?: number
  label: string
  kind: 'compensation' | 'gift'
  amount: string
  used: string
  remaining: string
  reclaimed: string
  issued_at: string
  expires_at: string | null
  closed_at: string | null
}

export interface GiftPerson { id: number; name: string; has_timed: boolean }
export interface GiftPanel { now: string; people?: GiftPerson[]; rows: GiftRow[] }
export interface GrantInput {
  kind: GiftRow['kind']
  label: string
  amount: string
  user_ids: number[]
  hours: number
  permanent: boolean
  confirm: boolean
  batch_id: string
}

export async function listGifts(admin = false) {
  return (await apiClient.get<GiftPanel>(admin ? '/admin/gift-credits' : '/user/gift-credits')).data
}
export async function grantGifts(input: GrantInput) {
  return (await apiClient.post<{ recipients: number; replayed: boolean }>('/admin/gift-credits', input)).data
}

export function giftUSD(value: string) {
  return '$' + Number(value).toLocaleString('en-US', {minimumFractionDigits: 2, maximumFractionDigits: 8})
}
export function giftTime(value: string) {
  return new Date(value).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })
}
export function giftClock(g: GiftRow, now: number) {
  if (!g.expires_at) return '永久有效'
  if (g.closed_at) return Number(g.reclaimed)>0 ? '已回收未用部分' : '已结算'
  const seconds = Math.ceil((Date.parse(g.expires_at) - now) / 1000)
  if (seconds <= 0) return '已到期 · 待结算'
  if (Number(g.remaining) === 0) return '已用完'
  const pad = (n:number) => String(n).padStart(2, '0')
  return '剩余 ' + [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60].map(pad).join(':')
}
