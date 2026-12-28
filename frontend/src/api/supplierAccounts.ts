import api from '@/api/client'

const base = '/supplier/accounts'

export const supplierAccounts = {
  acceptRate: (account: {id: number; rate_version: number}) => api.post(`${base}/${account.id}/accept-rate`, { rate_version: account.rate_version }),
  acceptAllRates: (accounts: {id: number; rate_version: number}[]) => api.post(`${base}/accept-rates`, { offers: accounts.map(({id, rate_version}) => ({id, rate_version})) }),
}
