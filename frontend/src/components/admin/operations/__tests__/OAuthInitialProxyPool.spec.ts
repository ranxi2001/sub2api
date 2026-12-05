import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ref } from 'vue'
import Pool from '../OAuthInitialProxyPool.vue'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
const { getAllWithCount } = vi.hoisted(() => ({ getAllWithCount: vi.fn() }))
vi.mock('@/api/admin/proxies', () => ({ getAllWithCount }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: ref('zh') }) }))
beforeEach(() => { localStorage.clear(); setActivePinia(createPinia()); getAllWithCount.mockResolvedValue([
 { id: 1, initial_static_eligible: true, name: 'static', protocol: 'http', host: '203.0.113.10', port: 8080, status: 'active', fallback_mode: 'none', expires_at: null, account_count: 2 },
 { id: 2, name: 'direct fallback', protocol: 'http', status: 'active', fallback_mode: 'direct' },
 { id: 3, name: 'managed', protocol: 'http', status: 'active', fallback_mode: 'none', mihomo_node_id: 'node' },
 { id: 4, name: 'expired', protocol: 'http', status: 'active', fallback_mode: 'none', expires_at: '2000-01-01T00:00:00Z' }
]) })
afterEach(() => vi.clearAllMocks())
it('keeps saved unavailable IDs and emits selected pool changes without rewriting other config', async () => {
 const w = mount(Pool, { props: { enabled: true, modelValue: [9], userId: 41 } }); await flushPromises()
 expect(w.find('[data-testid="static-proxy-1"]').exists()).toBe(true)
 for (const id of [2, 3, 4]) expect(w.find(`[data-testid="static-proxy-${id}"]`).exists()).toBe(false)
 expect(w.text()).toContain('#9')
 await w.get('[data-testid="static-proxy-1"]').setValue(true)
 expect(w.emitted('update:modelValue')?.[0]).toEqual([[9, 1]])
 w.unmount()
})
it('preserves selections on load failure and has an independent persistent announcement', async () => {
 getAllWithCount.mockRejectedValue(new Error('offline'))
 const store = useNewFeatureNoticeStore(), old = NEW_FEATURE_NOTICES.oauthInitialRPM, id = NEW_FEATURE_NOTICES.oauthInitialStaticProxy
 store.dismiss(41, old)
 const w = mount(Pool, { props: { enabled: true, modelValue: [9], userId: 41 } }); await flushPromises()
 expect(w.find('[role="alert"]').exists()).toBe(true); expect(w.emitted('update:modelValue')).toBeUndefined()
 expect(w.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
 await w.get('[data-testid="new-feature-badge"]').trigger('click'); expect(store.isDismissed(41, id)).toBe(true)
 w.unmount(); setActivePinia(createPinia())
 expect(useNewFeatureNoticeStore().isDismissed(41, id)).toBe(true); expect(useNewFeatureNoticeStore().isDismissed(41, old)).toBe(true)
 expect(useNewFeatureNoticeStore().isDismissed(41, 'future-static-proxy-C')).toBe(false)
})
