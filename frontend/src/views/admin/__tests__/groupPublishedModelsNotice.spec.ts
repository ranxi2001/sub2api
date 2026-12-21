import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import viewSource from '../GroupsView.vue?raw'
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
beforeEach(() => localStorage.clear())
const selector = '[data-testid="new-feature-badge"]'
it.each([0, 1])('shares the notice across group entry points, dismissal %i', async index => {
  expect(viewSource.match(/:notice-id="NEW_FEATURE_NOTICES\.groupPublishedModels"/g)).toHaveLength(2)
  expect(new Set(Object.values(NEW_FEATURE_NOTICES)).size).toBe(Object.values(NEW_FEATURE_NOTICES).length)
  const pinia = createPinia(), old = NEW_FEATURE_NOTICES.persistentProbe
  useNewFeatureNoticeStore(pinia).dismiss(41, old)
  const create = () => mount(NewFeatureBadge, { props: { noticeId: NEW_FEATURE_NOTICES.groupPublishedModels, userId: 41 }, global: { plugins: [pinia] } })
  const a = create(), b = create()
  await [a, b][index].get(selector).trigger('click')
  expect(a.find(selector).exists()).toBe(false); expect(b.find(selector).exists()).toBe(false)
  const fresh = createPinia()
  const reloaded = mount(NewFeatureBadge, { props: { noticeId: NEW_FEATURE_NOTICES.groupPublishedModels, userId: 41 }, global: { plugins: [fresh] } })
  const other = mount(NewFeatureBadge, { props: { noticeId: NEW_FEATURE_NOTICES.groupPublishedModels, userId: 42 }, global: { plugins: [fresh] } })
  const future = mount(NewFeatureBadge, { props: { noticeId: 'group-published-models-future-C', userId: 41 }, global: { plugins: [fresh] } })
  expect(reloaded.find(selector).exists()).toBe(false); expect(other.find(selector).exists()).toBe(true); expect(future.find(selector).exists()).toBe(true)
  expect(useNewFeatureNoticeStore(fresh).isDismissed(41, old)).toBe(true)
})
