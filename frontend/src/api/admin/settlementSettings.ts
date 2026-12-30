import { apiClient } from '../client'

export type BillingCurrency = 'USD' | 'CNY'

export interface SettlementSettings {
  currency: BillingCurrency
  usdToCnyRate: number
}

interface SettlementWireSettings {
  billing_settlement_currency: BillingCurrency
  billing_usd_to_cny_rate: number
}

export const defaultSettlementSettings: SettlementSettings = {
  currency: 'USD',
  usdToCnyRate: 0,
}

function fromWire(data: SettlementWireSettings): SettlementSettings {
  return {
    currency: data.billing_settlement_currency === 'CNY' ? 'CNY' : 'USD',
    usdToCnyRate: Number.isFinite(data.billing_usd_to_cny_rate) ? data.billing_usd_to_cny_rate : 0,
  }
}

const path = '/admin/settings/billing-settlement'

export const settlementSettingsAPI = {
  async get(): Promise<SettlementSettings> {
    return fromWire((await apiClient.get<SettlementWireSettings>(path)).data)
  },
  async update(settings: SettlementSettings): Promise<SettlementSettings> {
    const payload: SettlementWireSettings = {
      billing_settlement_currency: settings.currency,
      billing_usd_to_cny_rate: settings.usdToCnyRate,
    }
    return fromWire((await apiClient.put<SettlementWireSettings>(path, payload)).data)
  },
}
