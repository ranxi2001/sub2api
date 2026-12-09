import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AffiliateView from '../AffiliateView.vue'

const mocks = vi.hoisted(() => ({
  settings: { affiliate_enabled: false, agent_reseller_enabled: true },
  rates: vi.fn(), ledger: vi.fn(), totals: vi.fn(), save: vi.fn(),
  copy: vi.fn(), error: vi.fn(), success: vi.fn(),
}))
vi.mock('vue-i18n', async (importOriginal) => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ cachedPublicSettings: mocks.settings, showError: mocks.error, showSuccess: mocks.success }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ refreshUser: vi.fn() }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: mocks.copy }) }))
vi.mock('@/api/user', () => ({ default: {
  getAffiliateDetail: vi.fn().mockResolvedValue({user_id: 9, is_agent: true, aff_code: 'AGENTCODE', aff_count: 1, aff_quota: 0, aff_history_quota: 0, aff_frozen_quota: 0, effective_rebate_rate_percent: 20, invitees: [{user_id:11,email:'c***@test.invalid',username:'Customer',total_rebate:0}]}),
  getMyAgentGroupRates: mocks.rates, getMyAgentSettlements: mocks.ledger, getMyAgentTotals: mocks.totals, updateMyAgentSellMultiplier: mocks.save,
} }))
function render() { return mount(AffiliateView, { global: { stubs: { AppLayout: {template:'<main><slot/></main>'}, Icon:true } } }) }
beforeEach(() => {
 vi.clearAllMocks(); mocks.settings.affiliate_enabled=false; mocks.settings.agent_reseller_enabled=true
 mocks.rates.mockResolvedValue([{group_id:7,group_name:'Standard',purchase_multiplier:.7,sell_multiplier:.9,enabled:true}])
 mocks.ledger.mockResolvedValue([]); mocks.totals.mockResolvedValue({commission:0,pending:0,settled:0}); mocks.save.mockResolvedValue(undefined)
})
describe('Independent consumption commission workspace',()=>{
 it('shows invite code, customers and group pricing with recharge rebates disabled', async()=>{
  const view=render();await flushPromises()
  expect(view.text()).toContain('AGENTCODE');expect(view.text()).toContain('Customer');expect(view.text()).toContain('Standard')
  expect(view.text()).not.toContain('affiliate.stats.rebateRate');expect(view.text()).not.toContain('affiliate.tips.line2')
  const input=view.get('input[type="number"]');await input.setValue('1.1')
  const button=view.findAll('button').find(v=>v.text()==='common.save')!;await button.trigger('click');await flushPromises()
  expect(mocks.save).toHaveBeenCalledWith(7,1.1)
 })
 it('keeps history visible but disables repricing when consumption commissions are off',async()=>{
  mocks.settings.agent_reseller_enabled=false
  const view=render();await flushPromises()
  const button=view.findAll('button').find(v=>v.text()==='common.save')!
  expect(button.attributes('disabled')).toBeDefined();expect(view.text()).toContain('agentReseller.total')
 })
})
