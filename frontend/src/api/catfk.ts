import { apiClient } from './client'

export interface CatfkProduct {
  goods_key: string
  name: string
  stock?: number
  stock_status: 'unavailable' | 'low' | 'normal' | 'high'
  coupon_enabled: boolean
  minimum: number
  price: number
}

export interface CatfkQuote {
  original_amount: number
  coupon_price: number
  total_amount: number
}

export interface CatfkPayment {
  trade_no: string
  total_amount: number
  payurl?: string
  qrcode?: string
}

interface OrderStatus {
  status: 'pending' | 'paid' | 'redeemed'
  amount: number
}

export const catfk = {
  async products() {
    return (await apiClient.get<CatfkProduct[]>('/catfk/products')).data
  },
  async quote(goods_key: string, quantity: number, coupon_code: string) {
    return (await apiClient.post<CatfkQuote>('/catfk/quote', { goods_key, quantity, coupon_code })).data
  },
  async create(goods_key: string, quantity: number, coupon?: { coupon_code: string; expected_total: number }) {
    return (await apiClient.post<CatfkPayment>('/catfk/order', { goods_key, quantity, ...coupon })).data
  },
  async checkout(trade_no: string) {
    return (await apiClient.post<CatfkPayment>('/catfk/checkout', { trade_no })).data
  },
  async check(trade_no: string, redeem = false) {
    const endpoint = redeem ? '/catfk/redeem' : '/catfk/query'
    return (await apiClient.post<OrderStatus>(endpoint, { trade_no })).data
  },
}
