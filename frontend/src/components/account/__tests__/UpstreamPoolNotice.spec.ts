import panelSource from '../../admin/operations/UpstreamPools.vue?raw'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import UpstreamPoolNotice from '../UpstreamPoolNotice.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import modalSource from '../CreateAccountModal.vue?raw'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
beforeEach(() => localStorage.clear())

const badge = '[data-testid="new-feature-badge"]'
const previous = NEW_FEATURE_NOTICES.persistentProbe
const future = 'upstream-pools-future-announcement-C'

describe('upstream pool feature notice', () => {
  it('is registered uniquely and placed beside the create-account pool entry', () => {
    expect(new Set(Object.values(NEW_FEATURE_NOTICES)).size).toBe(Object.values(NEW_FEATURE_NOTICES).length)
    expect(panelSource).toContain('<UpstreamPoolNotice v-if="userId" :user-id="userId" />')
    expect(modalSource).toMatch(/data-testid="open-upstream-pool"[^\n]*\n\s*<UpstreamPoolNotice :user-id="authStore\.user\?\.id" \/>/)
  })

  it.each([0, 1])('dismisses both entries when entry %i is clicked and persists by admin across A, B, C', async (clicked) => {
    const pinia = createPinia()
    const store = useNewFeatureNoticeStore(pinia)
    store.dismiss(41, previous)
    const first = mount(UpstreamPoolNotice, { props: { userId: 41 }, global: { plugins: [pinia] } })
    const second = mount(NewFeatureBadge, { props: { userId: 41, noticeId: NEW_FEATURE_NOTICES.upstreamPools }, global: { plugins: [pinia] } })
    const otherAdmin = mount(UpstreamPoolNotice, { props: { userId: 42 }, global: { plugins: [pinia] } })
    expect(first.find(badge).exists()).toBe(true)
    expect(second.find(badge).exists()).toBe(true)
    await [first, second][clicked].get(badge).trigger('click')
    expect(first.find(badge).exists()).toBe(false)
    expect(second.find(badge).exists()).toBe(false)
    expect(otherAdmin.find(badge).exists()).toBe(true)
    first.unmount(); second.unmount(); otherAdmin.unmount()

    const reloadedPinia = createPinia()
    const reloaded = mount(UpstreamPoolNotice, { props: { userId: 41 }, global: { plugins: [reloadedPinia] } })
    const otherReloaded = mount(UpstreamPoolNotice, { props: { userId: 42 }, global: { plugins: [reloadedPinia] } })
    const next = mount(NewFeatureBadge, { props: { userId: 41, noticeId: future }, global: { plugins: [reloadedPinia] } })
    expect(reloaded.find(badge).exists()).toBe(false)
    expect(otherReloaded.find(badge).exists()).toBe(true)
    expect(next.find(badge).exists()).toBe(true)
    expect(useNewFeatureNoticeStore(reloadedPinia).isDismissed(41, previous)).toBe(true)
  })
})
