import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AdminAgentResellerView from '../AdminAgentResellerView.vue'

const mocks=vi.hoisted(()=>({listAgents:vi.fn(),listRates:vi.fn(),listLedger:vi.fn(),totals:vi.fn(),purchase:vi.fn(),enabled:vi.fn(),error:vi.fn()}))
vi.mock('vue-i18n', async (importOriginal) => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app',()=>({useAppStore:()=>({showError:mocks.error,showSuccess:vi.fn()})}))
vi.mock('@/stores/auth',()=>({useAuthStore:()=>({user:{id:1}})}))
vi.mock('@/api/admin',()=>({default:{groups:{getAll:vi.fn().mockResolvedValue([{id:7,name:'Group 7',subscription_type:'standard'}])},affiliates:{
 listAgents:mocks.listAgents,listAgentRates:mocks.listRates,listAgentLedger:mocks.listLedger,getAgentTotals:mocks.totals,setAgentPurchaseRate:mocks.purchase,setAgentEnabled:mocks.enabled,
}}}))
function render(){return mount(AdminAgentResellerView,{global:{stubs:{AppLayout:{template:'<main><slot/></main>'},NewFeatureBadge:true,ConfirmDialog:true}}})}
beforeEach(()=>{
 vi.clearAllMocks()
 mocks.listAgents.mockResolvedValue([{user_id:9,email:'agent@example.invalid',username:'Agent Nine',is_agent:true,aff_code:'NINE'}])
 mocks.listRates.mockResolvedValue([{group_id:7,group_name:'Group 7',purchase_multiplier:.7,sell_multiplier:.9,enabled:true}])
 mocks.listLedger.mockResolvedValue([]);mocks.totals.mockResolvedValue({commission:0,pending:0,settled:0});mocks.purchase.mockResolvedValue(undefined)
})
describe('Agent management',()=>{
 it('selects an existing agent and saves only its group purchase price',async()=>{
  const view=render();await flushPromises()
  await view.findAll('button').find(b=>b.text().includes('Agent Nine'))!.trigger('click');await flushPromises()
  expect(mocks.listRates).toHaveBeenCalledWith(9)
  const inputs=view.findAll('input[type="number"]');await inputs.at(-1)!.setValue('0.8')
  await view.findAll('button').find(b=>b.text()==='common.save')!.trigger('click');await flushPromises()
  expect(mocks.purchase).toHaveBeenCalledWith(9,7,.8)
  expect(mocks.enabled).not.toHaveBeenCalled()
 })
 it('rejects stale selection results so they cannot reprice another agent',async()=>{
  let finish!: (v: unknown)=>void
  mocks.listRates.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}))
  mocks.listAgents.mockResolvedValue([{user_id:9,email:'nine@example.invalid',username:'Nine',is_agent:true},{user_id:10,email:'ten@example.invalid',username:'Ten',is_agent:true}])
  const view=render();await flushPromises()
  await view.findAll('button').find(b=>b.text().includes('Nine'))!.trigger('click')
  await view.findAll('button').find(b=>b.text().includes('Ten'))!.trigger('click');await flushPromises()
  finish([{group_id:99,group_name:'Stale Group',purchase_multiplier:1,sell_multiplier:1,enabled:true}]);await flushPromises()
  expect(view.text()).not.toContain('Stale Group')
 })
})
