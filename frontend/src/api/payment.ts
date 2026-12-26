/**
 * User Payment API endpoints
 * Handles payment operations for regular users
 */

import { apiClient } from './client'
import type {
  PaymentConfig,
  SubscriptionPlan,
  MethodLimitsResponse,
  CheckoutInfoResponse,
  CreateOrderRequest,
  CreateOrderResult,
  PaymentOrder
} from '@/types/payment'
import type { BasePaginationResponse } from '@/types'

export interface PublicOrderVerifyResult {
  out_trade_no: string
  status: string
  paid: boolean
  created_at: string
  expires_at: string
}

export interface CryptoCheckout {
  network_status?: 'healthy' | 'delayed' | 'checking'
  order_id: number
  out_trade_no: string
  status: string
  network: string
  crypto: string
  address: string
  crypto_amount: string
  fiat_amount: string
  currency: string
  expires_at: string
  confirming: boolean
  transaction_hash?: string
}

export interface LiandongCatalog {
  channel: 'WeixinNative'
  display_name: string
  faces: number[]
  /** Total prices in fen, keyed by face value. */
  prices?: Record<string, number>
  fee_rate: number
}

export type LiandongReadiness = 'ready' | 'disabled' | 'unconfigured' | 'proxy_error' | 'auth_expired' | 'challenge' | 'offline' | 'failed'

export interface LiandongOrderResult {
  trade_no: string
  total_amount: number
  qrcode: string
}

export interface LiandongCheckResult {
  status: 'pending' | 'paid' | 'redeemed' | 'closed'
  amount: number
  native_qr?: string
}

export const paymentAPI = {
  liandongProducts: () => apiClient.get<LiandongCatalog>('/liandong/products'),
  liandongReadiness: () => apiClient.post<{ status: LiandongReadiness }>('/liandong/readiness', {}),
  liandongOrder: (face: number, expectedTotal: number, couponId = 0) =>
    apiClient.post<LiandongOrderResult>('/liandong/order', { face, coupon_id: couponId, expected_total: expectedTotal }),
  liandongCheck: (trade: string) => apiClient.post<LiandongCheckResult>('/liandong/check', { trade_no: trade }),
  liandongCancel: (trade: string) => apiClient.post<LiandongCheckResult>('/liandong/cancel', { trade_no: trade }),

  claimBinanceOrder(id: number, binanceOrderId: string) {
    return apiClient.post<PaymentOrder>(`/payment/orders/${id}/binance-claim`, { binance_order_id: binanceOrderId })
  },
  getCryptoCheckout(outTradeNo: string) {
    return apiClient.get<CryptoCheckout>(`/payment/crypto/${encodeURIComponent(outTradeNo)}`)
  },
  /** Get payment configuration (enabled types, limits, etc.) */
  getConfig() {
    return apiClient.get<PaymentConfig>('/payment/config')
  },

  /** Get available subscription plans */
  getPlans() {
    return apiClient.get<SubscriptionPlan[]>('/payment/plans')
  },

  /** Get all checkout page data in a single call */
  getCheckoutInfo() {
    return apiClient.get<CheckoutInfoResponse>('/payment/checkout-info')
  },

  /** Get payment method limits and fee rates */
  getLimits() {
    return apiClient.get<MethodLimitsResponse>('/payment/limits')
  },

  /** Create a new payment order */
  createOrder(data: CreateOrderRequest) {
    return apiClient.post<CreateOrderResult>('/payment/orders', data)
  },

  /** Get current user's orders */
  getMyOrders(params?: { page?: number; page_size?: number; status?: string }) {
    return apiClient.get<BasePaginationResponse<PaymentOrder>>('/payment/orders/my', { params })
  },

  /** Get a specific order by ID */
  getOrder(id: number) {
    return apiClient.get<PaymentOrder>(`/payment/orders/${id}`)
  },

  /** Cancel a pending order */
  cancelOrder(id: number) {
    return apiClient.post(`/payment/orders/${id}/cancel`)
  },

  /** Verify order payment status with upstream provider */
  verifyOrder(outTradeNo: string) {
    return apiClient.post<PaymentOrder>('/payment/orders/verify', { out_trade_no: outTradeNo })
  },

  /** Legacy-compatible public order lookup by out_trade_no */
  verifyOrderPublic(outTradeNo: string) {
    return apiClient.post<PublicOrderVerifyResult>('/payment/public/orders/verify', { out_trade_no: outTradeNo })
  },

  /** Resolve an order from a signed resume token without auth */
  resolveOrderPublicByResumeToken(resumeToken: string) {
    return apiClient.post<PublicOrderVerifyResult>('/payment/public/orders/resolve', { resume_token: resumeToken })
  },

  /** Request a refund for a completed order */
  requestRefund(id: number, data: { reason: string }) {
    return apiClient.post(`/payment/orders/${id}/refund-request`, data)
  },

  /** Get provider instance IDs that allow user refund */
  getRefundEligibleProviders() {
    return apiClient.get<{ provider_instance_ids: string[] }>('/payment/orders/refund-eligible-providers')
  }
}
