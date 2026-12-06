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
 { id: 1, initial_static_eligible: true, name: 'static', protocol: 'http', host: '203.0.113.10', port: 8080, status: 'active', fallback_mode: 'none', expires_at: null, account_count: 2, oauth_usage_today: 7 },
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

it('shows daily OAuth selections separately from account bindings, including zero and unavailable counts', async () => {
 getAllWithCount.mockResolvedValue([1, 2, 3].map(id => ({ id, name: `IP ${id}`, initial_static_eligible: true, protocol: 'http', status: 'active', fallback_mode: 'none', account_count: 9, oauth_usage_today: id === 1 ? 7 : id === 2 ? 0 : undefined })))
 const w = mount(Pool, { props: { enabled: true, modelValue: [], userId: 41 } }); await flushPromises()
 expect(w.findAll('th').map(th => th.text())).toContain('autoConfig.staticProxy.todayCount')
 expect(w.get('[data-testid="oauth-usage-1"]').text()).toBe('7')
 expect(w.get('[data-testid="oauth-usage-2"]').text()).toBe('0')
 expect(w.get('[data-testid="oauth-usage-3"]').text()).toBe('—')
 const store = useNewFeatureNoticeStore()
 store.dismiss(41, NEW_FEATURE_NOTICES.oauthInitialStaticProxy)
 await flushPromises()
 expect(w.findAllComponents({ name: 'NewFeatureBadge' }).find(c => c.props('noticeId') === NEW_FEATURE_NOTICES.oauthDailyProxyUsage)?.text()).not.toBe('')
 w.unmount()
})

it('shares the daily notice dismissal across entries and persists it without reviving older notices', async () => {
 const store = useNewFeatureNoticeStore(), id = NEW_FEATURE_NOTICES.oauthDailyProxyUsage
 store.dismiss(41, NEW_FEATURE_NOTICES.oauthInitialStaticProxy)
 const a = mount(Pool, { props: { enabled: false, userId: 41 } })
 const b = mount(Pool, { props: { enabled: false, userId: 41 } })
 await flushPromises()
 expect(a.findAll('[data-testid="new-feature-badge"]')).toHaveLength(1)
 await a.get('[data-testid="new-feature-badge"]').trigger('click')
 expect(b.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
 a.unmount(); b.unmount(); setActivePinia(createPinia())
 expect(useNewFeatureNoticeStore().isDismissed(41, id)).toBe(true)
 expect(useNewFeatureNoticeStore().isDismissed(41, NEW_FEATURE_NOTICES.oauthInitialStaticProxy)).toBe(true)
 expect(useNewFeatureNoticeStore().isDismissed(41, 'future-daily-proxy-C')).toBe(false)
})
