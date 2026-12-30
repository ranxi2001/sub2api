import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import CustomApiEditor from '../CustomApiEditor.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { apiExamples } from '../customApiExamples'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { englishTexts } from './texts'
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 101 } }) }))
vi.mock('@/api/admin/accounts', () => ({ list: vi.fn() }))
vi.mock('@/api/admin/customUpstream', () => ({ customUpstreamAPI: { read: vi.fn(), test: vi.fn() } }))
const storage = 'sub2api:new-feature-notices:v1:101'
function open() {
 return mount(CustomApiEditor, {
  props: { existing: apiExamples.seedance.api as never, taken: [], root: 'https://example.com', busy: false, error: '' },
  global: { plugins: [createPinia(), englishTexts()], stubs: {
   BaseDialog: { template: '<div><slot/><slot name="footer"/></div>' },
   ConfirmDialog: true, Icon: true, CustomApiTrial: true
  } }
 })
}
beforeEach(() => localStorage.clear())
describe('custom usage notice', () => {
 it('survives reload and stays independent of older and later notices', async () => {
  const old = NEW_FEATURE_NOTICES.customUpstream
  const current = NEW_FEATURE_NOTICES.customUsageProfiles
  const later = NEW_FEATURE_NOTICES.customTaskPrices
  expect(new Set([old, current, later]).size).toBe(3)
  localStorage.setItem(storage, JSON.stringify([old]))
  const first = open()
  const usageBadge = '[data-testid="new-feature-badge"]:not([data-testid="task-prices-editor"] *)'
  await first.get(usageBadge).trigger('click')
  expect(first.find(usageBadge).exists()).toBe(false)
  expect(JSON.parse(localStorage.getItem(storage)!)).toEqual([old, current])
  first.unmount()
  const reloaded = open()
  expect(reloaded.find(usageBadge).exists()).toBe(false)
  expect(reloaded.find('[data-testid="task-prices-editor"] [data-testid="new-feature-badge"]').exists()).toBe(true)
  expect(JSON.parse(localStorage.getItem(storage)!)).not.toContain(later)
  reloaded.unmount()
  const future = mount(NewFeatureBadge, { props: { userId: 101, noticeId: later }, global: { plugins: [createPinia(), englishTexts()] } })
  expect(future.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
  future.unmount()
 })
})
