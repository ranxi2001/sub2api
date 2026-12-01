import { mount,flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach,describe,it,expect,vi } from 'vitest'
import AIOpsFoundation from '../AIOpsFoundation.vue'
import en from '@/i18n/locales/en/aiOpsFoundation'
import zh from '@/i18n/locales/zh/aiOpsFoundation'
import aiOps from '@/i18n/locales/en/aiOps'
const {api,auth}=vi.hoisted(()=>({api:{read:vi.fn(),policies:vi.fn(),incidents:vi.fn(),save:vi.fn(),investigate:vi.fn()},auth:{isAdmin:true,user:{id:1}}}))
vi.mock('@/api/admin/aiOpsFoundation',()=>({aiOpsFoundationAPI:api}))
vi.mock('@/api/admin/groups',()=>({getAll:vi.fn(async()=>[{id:2,name:'Fixture group'}])}))
vi.mock('@/stores/auth',()=>({useAuthStore:()=>auth}))
const mountView=(locale='en')=>mount(AIOpsFoundation,{global:{plugins:[createI18n({legacy:false,locale,messages:{en:{aiOpsFoundation:en,aiOps},zh:{aiOpsFoundation:zh,aiOps}}})],stubs:{NewFeatureBadge:true}}})
beforeEach(()=>{auth.isAdmin=true;Object.values(api).forEach(f=>f.mockReset());api.policies.mockResolvedValue({items:[],control_enabled:false});api.incidents.mockResolvedValue({items:[]});api.read.mockResolvedValue({scope:{group_id:2,model:'fixture'},group_name:'Fixture group',observed_at:new Date().toISOString(),sla:null,capacity_errors:3,eligible_count:0,candidates:[],requests:[],sources:{sla:'unavailable',requests:'ok',scheduling:'ok'}})})
describe('AI foundation',()=>{
 it.each(['en','zh'])('reads metadata without paid or production writes in %s',async locale=>{const w=mountView(locale);await flushPromises();expect(api.policies).toHaveBeenCalledOnce();expect(api.save).not.toHaveBeenCalled();expect(api.investigate).not.toHaveBeenCalled();w.unmount()})
 it('blocks observers',async()=>{auth.isAdmin=false;const w=mountView();await flushPromises();expect(api.policies).not.toHaveBeenCalled();expect(w.find('[data-testid="ai-foundation"]').exists()).toBe(false);w.unmount()})
 it('clears stale evidence on a failed refresh and blocks save without consent',async()=>{const w=mountView();await flushPromises();await w.get('[data-testid="ai-foundation-group"]').setValue('2');await w.get('[data-testid="ai-foundation-model"]').setValue('fixture');await w.get('form').trigger('submit');await flushPromises();expect(w.text()).toContain(en.sla);expect(w.get('[data-testid="ai-foundation-save"]').attributes('disabled')).toBeDefined();api.read.mockRejectedValue(new Error('offline'));await w.get('form').trigger('submit');await flushPromises();expect(w.text()).toContain(en.failed);expect(w.find('[data-testid="ai-foundation-save"]').exists()).toBe(false);expect(api.save).not.toHaveBeenCalled();w.unmount()})
 it('allows disabling a saved policy whose backup no longer appears in current candidates',async()=>{
  const policy={id:7,revision:9,group_id:2,model:'fixture',mode:'automatic',backups:[{account_id:55,revision:6}],min_errors:3,confirmation_seconds:30,cooldown_seconds:300,daily_limit:10}
  api.policies.mockResolvedValue({items:[policy],control_enabled:true});api.save.mockResolvedValue({...policy,revision:10,mode:'disabled'})
  const w=mountView();await flushPromises();await w.get('[data-testid="ai-foundation-group"]').setValue('2');await w.get('[data-testid="ai-foundation-model"]').setValue('fixture');await w.get('form').trigger('submit');await flushPromises()
  await w.get('[data-testid="ai-foundation-mode"]').setValue('disabled');await w.get('[data-testid="ai-foundation-consent"]').setValue(true);await w.get('[data-testid="ai-foundation-save"]').trigger('click');await flushPromises()
  expect(api.save).toHaveBeenCalledWith(expect.objectContaining({revision:9,mode:'disabled',backups:[{account_id:55,revision:6}]}));w.unmount()
 })

})
