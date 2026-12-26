import { mount, flushPromises } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { describe, it, expect, vi } from 'vitest'
import ChannelConfig from '../ChannelConfigView.vue'
import { profitScopeFromQuery } from '../channelConfigScope'
vi.mock('vue-i18n', async (importOriginal) => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/auth',()=>({useAuthStore:()=>({user:{id:1}})}))
vi.mock('@/components/layout/AppLayout.vue',()=>({default:{template:'<main><slot /></main>'}}))
vi.mock('@/components/admin/operations/SmartOpsNav.vue',()=>({default:{template:'<nav />'}}))
vi.mock('@/components/common/NewFeatureBadge.vue',()=>({default:{template:'<span />'}}))
vi.mock('@/components/admin/operations/ProfitAnalytics.vue',()=>({default:{template:'<div data-testid="profit" />'}}))
vi.mock('@/components/admin/operations/MatureProvidersPanel.vue',()=>({default:{template:'<div data-testid="providers" />'}}))
vi.mock('../AccountOpsView.vue',()=>({default:{template:'<div data-testid="accounts" />'}}))
vi.mock('@/api/admin/upstreamChannels',()=>({listUpstreamChannels:vi.fn(async()=>({items:[],total:0})),getUpstreamChannel:vi.fn(),saveUpstreamChannel:vi.fn(),deleteUpstreamChannel:vi.fn(),getChannelMembers:vi.fn(async()=>[])}))
vi.mock('@/api/admin/matureProviders',()=>({listProviders:vi.fn(async()=>({items:[],total:0}))}))
vi.mock('@/api/admin/profitOperations',()=>({listProfitProviders:vi.fn(async()=>[]),linkProfitChannel:vi.fn()}))
describe('channel configuration',()=>{
 it('preserves legacy query filters without adopting arbitrary fields',()=>{
  expect(profitScopeFromQuery({channel_id:'7',account_id:'42',page:'2',model:'fixture',from:'2026-11-01T00:00:00Z',panel:'profit',token:'discard'})).toEqual({channel_id:7,account_id:42,page:2,model:'fixture',from:'2026-11-01T00:00:00Z'})
 })
 it.each(['', '?panel=accounts', '?panel=channels', '?panel=profit'])('shows the channel directory without the migrated profit panels at %s', async query => {
  const router = createRouter({ history: createMemoryHistory(), routes: [{path:'/admin/channel-config',component:ChannelConfig}] })
  await router.push('/admin/channel-config' + query)
  const w = mount(ChannelConfig, {global:{plugins:[router]}})
  await flushPromises()
  // C1: the page is the full channel directory plus the embedded account-ops
  // section (always mounted, scoped by the channel/account props); the
  // profit panels moved to the profit dashboard (C2) and must not render
  // here anymore. Legacy ?panel= queries no longer switch layouts.
  expect(w.find('[data-testid="channel-directory"]').exists()).toBe(true)
  expect(w.find('[data-testid="profit"]').exists()).toBe(false)
  expect(w.find('[data-testid="accounts"]').exists()).toBe(true)
  // Providers are managed on the page itself, above the channel directory.
  await vi.waitFor(() => expect(w.find('[data-testid="providers"]').exists()).toBe(true))
  expect(w.html().indexOf('data-testid="providers"')).toBeLessThan(w.html().indexOf('data-testid="channel-directory"'))
  w.unmount()
 })
})
