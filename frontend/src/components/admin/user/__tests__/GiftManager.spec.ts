import { describe,expect,it,vi } from 'vitest'
import { mount,flushPromises } from '@vue/test-utils'
import { giftClock, giftUSD, type GiftRow } from '@/api/gifts'
import GiftManager from '../GiftManager.vue'
const mock=vi.hoisted(()=>({get:vi.fn(),post:vi.fn()}))
vi.mock('@/api/client',()=>({apiClient:mock}))
vi.mock('@/components/auth/TotpStepUpDialog.vue',()=>({default:{template:'<div />'}}))

describe('balance gifts',()=>{
  it('displays hours, expiration and precise unused fractions',()=>{
    const now=Date.now()
    const row={expires_at:new Date(now+72*3600000).toISOString(),remaining:'5.1'} as GiftRow
    expect(giftClock(row,now)).toContain('72:00:00')
    expect(giftClock(row,now+72*3600000)).toContain('待结算')
    expect(giftUSD('0.00009600')).toBe('$0.000096')
    expect(giftClock({...row,expires_at:null},now)).toBe('永久有效')
  })
  it('requires operator confirmation and skips already covered users in timed mode',async()=>{
    mock.get.mockResolvedValue({data:{people:[{id:2,name:'alpha',has_timed:true},{id:3,name:'beta',has_timed:false}],rows:[],now:new Date().toISOString()}})
    mock.post.mockResolvedValue({data:{recipients:1,replayed:false}})
    const w=mount(GiftManager,{props:{initialIds:[2,3]},global:{stubs:{BaseDialog:{template:'<div><slot/><slot name="footer"/></div>'}}}})
    await flushPromises()
    const btn=(str:string)=>w.findAll('button').find(b=>b.text().includes(str))!
    expect(w.text()).toContain('已选 1 人')
    expect(w.findAll('input[type=checkbox]')[0].attributes('disabled')).toBeDefined()
    await w.find('input[inputmode=decimal]').setValue('15.25')
    await w.find('input[maxlength]').setValue('Test campaign')
    await btn('预览发放').trigger('click')
    expect(mock.post).not.toHaveBeenCalled()
    expect(btn('确认发放').attributes('disabled')).toBeDefined()
    await w.find('input[type=checkbox]').setValue(true)
    await btn('确认发放').trigger('click');await flushPromises()
    expect(mock.post).toHaveBeenCalledTimes(1)
    expect(mock.post.mock.calls[0][1]).toMatchObject({user_ids:[3],label:'Test campaign',hours:72,permanent:false,amount:'15.25',confirm:true})
    w.unmount()
  })
})
