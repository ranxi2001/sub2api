import { apiClient } from '../client'

export interface CryptoWallet {
  id: number
  name: string
  address: string
  trade_type: string
  status: number
  remark: string
}

export interface CryptoRate {
  id: number
  fiat: string
  crypto: string
  rate: string
}

export interface CryptoRatePolicy {
  crypto: string
  fiat: string
  source: 'coingecko' | 'binance_c2c' | 'c2c_dual' | 'manual'
  adjustment: string
  fixed_rate: string
  trade_type: string
}
export interface CryptoRatePolicyView extends CryptoRatePolicy {
  base_rate: string
  effective_rate: string
  quoted_at: string
  error?: string
}

export interface CollectionConfig {
  settings: Record<string, string>
  secret_configured: Record<string, boolean>
  wallets: CryptoWallet[]
  rates: CryptoRate[]
  rate_policies?: CryptoRatePolicyView[]
  stats: Record<string, { block: string; succ: string; time: number; head?: string; status?: string; error?: string; endpoint?: string; failover?: boolean }>
  node_checks?: Record<string, { status: string; checked_at: number; error?: string }>
}

const base = '/admin/payment/bepusdt'
export const bepusdtAPI = {
  get: () => apiClient.get<CollectionConfig>(base),
  checkNodes: () => apiClient.post<{ node_checks: NonNullable<CollectionConfig['node_checks']> }>(`${base}/nodes/check`, {}, { timeout: 90000 }),
  saveSettings: (settings: Record<string, string>) => apiClient.put(`${base}/settings`, { settings }),
  saveWallet: (wallet: CryptoWallet) => wallet.id
    ? apiClient.put(`${base}/wallets/${wallet.id}`, wallet)
    : apiClient.post(`${base}/wallets`, wallet),
  deleteWallet: (id: number) => apiClient.delete(`${base}/wallets/${id}`),
  syncRates: () => apiClient.post(`${base}/rates/sync`, {}, { timeout: 60000 }),
  saveRatePolicy: (policy: CryptoRatePolicy) => apiClient.put(`${base}/rate-policy`, policy),
  saveRate: (fiat: string, crypto: string, rate: string) => apiClient.post(`${base}/rates`, { fiat, crypto, rate }),
}
