import { expect,it,vi } from 'vitest'
import { mount,flushPromises } from '@vue/test-utils'
import WeeklyPriority from '../WeeklyPriority.vue'
const mock=vi.hoisted(()=>({get:vi.fn(),put:vi.fn()}))
vi.mock('@/api/client',()=>({apiClient:mock}))
vi.mock('@/components/auth/TotpStepUpDialog.vue',()=>({default:{template:'<div />'}}))
vi.mock('@/components/common/NewFeatureBadge.vue',()=>({default:{template:'<span />'}}))
it('validates the pair and saves only rule fields',async()=>{
 const p={primary:2,backup:1,enabled:true,threshold:75,revision:1}
 const data={...p,accounts:[{id:1,name:'main',priority:2},{id:2,name:'first',priority:1,used:'74',pause:'0.65'}]}
 mock.get.mockResolvedValue({data})
 mock.put.mockResolvedValue({data:{...data,revision:2}})
 const w=mount(WeeklyPriority,{global:{stubs:{BaseDialog:{template:'<div><slot/></div>'}}}})
 await w.get('button').trigger('click')
 await flushPromises()
 expect(w.text()).toContain('74%')
 expect(w.text()).toContain('65%')
 const s=w.findAll('select')[1]
 await s.setValue('2')
 const save=w.findAll('button')[2]
 expect(save.attributes('disabled')).toBeDefined()
 await s.setValue('1')
 await save.trigger('click')
 await flushPromises()
 expect(mock.put).toHaveBeenCalledWith('/admin/weekly-priority',p)
 expect(w.emitted('saved')).toBeTruthy()
})
