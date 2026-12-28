import { mount, flushPromises } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { describe, it, expect, vi } from 'vitest'
import ChannelConfig from '../ChannelConfigView.vue'
import { profitScopeFromQuery } from '../channelConfigScope'

const { openNew } = vi.hoisted(() => ({ openNew: vi.fn() }))

vi.mock('vue-i18n', async (importOriginal) => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/auth',()=>({useAuthStore:()=>({user:{id:1}})}))
vi.mock('@/components/layout/AppLayout.vue',()=>({default:{template:'<main><slot /></main>'}}))
vi.mock('@/components/admin/operations/SmartOpsNav.vue',()=>({default:{template:'<nav />'}}))
vi.mock('@/components/common/NewFeatureBadge.vue',()=>({default:{template:'<span />'}}))
vi.mock('@/components/admin/operations/ProfitAnalytics.vue',()=>({default:{template:'<div data-testid="profit" />'}}))
vi.mock('@/components/admin/operations/MatureProvidersPanel.vue', () => ({
 default: {
  template: '<div data-testid="providers" />',
  methods: { openNew }
 }
}))
vi.mock('../AccountOpsView.vue',()=>({default:{template:'<div data-testid="accounts" />'}}))
vi.mock('@/api/admin/upstreamChannels',()=>({listUpstreamChannels:vi.fn(async()=>({items:[],total:0})),getUpstreamChannel:vi.fn(),saveUpstreamChannel:vi.fn(),deleteUpstreamChannel:vi.fn(),getChannelMembers:vi.fn(async()=>[])}))
vi.mock('@/api/admin/matureProviders',()=>({listProviders:vi.fn(async()=>({items:[],total:0}))}))
vi.mock('@/api/admin/profitOperations',()=>({listProfitProviders:vi.fn(async()=>[]),linkProfitChannel:vi.fn()}))
describe('channel configuration',()=>{
 it('preserves legacy query filters without adopting arbitrary fields',()=>{
  expect(profitScopeFromQuery({channel_id:'7',account_id:'42',page:'2',model:'fixture',from:'2026-11-01T00:00:00Z',panel:'profit',token:'discard'})).toEqual({channel_id:7,account_id:42,page:2,model:'fixture',from:'2026-11-01T00:00:00Z'})
 })
 it('enables the connect action when the upstream panel can open it', async () => {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/channel-config', component: ChannelConfig }] })
  await router.push('/admin/channel-config')
  const wrapper = mount(ChannelConfig, { global: { plugins: [router] } })
  const connect = wrapper.get('[data-testid="connect-new-upstream"]')

  expect(connect.attributes('disabled')).toBeDefined()
  await vi.waitFor(() => expect(connect.attributes('disabled')).toBeUndefined())
  await connect.trigger('click')
  expect(openNew).toHaveBeenCalledTimes(1)

  wrapper.unmount()
 })
 it.each([
  ['', false], ['?panel=accounts', true], ['?panel=channels', true],
  ['?panel=profit', false], ['?account_id=42', true], ['?channel_id=7', true]
 ])('opens the directory and account tools for applicable deep links at %s', async (query, expanded) => {
  const router = createRouter({ history: createMemoryHistory(), routes: [{path:'/admin/channel-config',component:ChannelConfig}] })
  await router.push('/admin/channel-config' + query)
  const w = mount(ChannelConfig, {global:{plugins:[router]}})
  await flushPromises()
  expect(w.get('details').element.open).toBe(expanded)
  expect(w.find('[data-testid="channel-directory"]').exists()).toBe(expanded)
  expect(w.find('[data-testid="profit"]').exists()).toBe(false)
  await vi.waitFor(() => expect(w.find('[data-testid="accounts"]').exists()).toBe(expanded))
  await vi.waitFor(() => expect(w.find('[data-testid="providers"]').exists()).toBe(true))
  if (expanded) expect(w.html().indexOf('data-testid="providers"')).toBeLessThan(w.html().indexOf('data-testid="channel-directory"'))
  w.unmount()
 })
})
