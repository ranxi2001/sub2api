import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ref } from 'vue'
import Pool from '../OAuthInitialProxyPool.vue'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, args?: { count?: number }) => args?.count === undefined ? key : `${key}:${args.count}`, locale: ref('zh') }) }))
beforeEach(() => { localStorage.clear(); setActivePinia(createPinia()) })
it('summarizes a large pool and links to IP management without proxy selection controls', async () => {
 const ids = Array.from({ length: 1000 }, (_, i) => i + 1)
 const w = mount(Pool, { props: { enabled: true, modelValue: ids, userId: 41 } })
 expect(w.get('[data-testid="oauth-pool-count"]').text()).toContain('1000')
 expect(w.get('[data-testid="manage-oauth-pool"]').attributes('href')).toBe('/admin/proxies#oauth')
 expect(w.findAll('input[type="checkbox"]')).toHaveLength(1)
 await w.get('[data-testid="auto-proxy-enabled"]').setValue(false)
 expect(w.emitted('update:enabled')?.[0]).toEqual([false])
 expect(w.emitted('update:modelValue')).toBeUndefined()
 w.unmount()
})
it('shows an empty-pool action without changing stored IDs', () => {
 const w = mount(Pool, { props: { enabled: true, modelValue: [] } })
 expect(w.get('[role="alert"]').text()).toBe('autoConfig.oauthPool.empty')
 expect(w.emitted('update:modelValue')).toBeUndefined()
 w.unmount()
})
it('shares the management notice across entries and persists it without reviving older notices', async () => {
 const store = useNewFeatureNoticeStore(), id = NEW_FEATURE_NOTICES.oauthProxyPoolManagement
 store.dismiss(41, NEW_FEATURE_NOTICES.oauthInitialStaticProxy)
 const a = mount(Pool, { props: { enabled: false, userId: 41 } })
 const b = mount(Pool, { props: { enabled: false, userId: 41 } })
 expect(a.findAll('[data-testid="new-feature-badge"]')).toHaveLength(1)
 await a.get('[data-testid="new-feature-badge"]').trigger('click'); await flushPromises()
 expect(b.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
 a.unmount(); b.unmount(); setActivePinia(createPinia())
 expect(useNewFeatureNoticeStore().isDismissed(41, id)).toBe(true)
 expect(useNewFeatureNoticeStore().isDismissed(41, NEW_FEATURE_NOTICES.oauthInitialStaticProxy)).toBe(true)
 expect(useNewFeatureNoticeStore().isDismissed(41, 'future-oauth-pool-C')).toBe(false)
})
