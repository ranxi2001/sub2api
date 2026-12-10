import { createPinia } from 'pinia'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, it, expect } from 'vitest'
import Fields from '../PoolErrorGuardFields.vue'
import { readPoolErrorGuard, validPoolErrorGuard, applyPoolErrorGuard } from '@/utils/poolErrorGuard'
import en from '@/i18n/locales/en'

describe('Pool error-rate account controls', () => {
  it('keeps existing accounts disabled and preserves explicit configuration', () => {
    expect(readPoolErrorGuard().enabled).toBe(false)
    const saved = { enabled: true, threshold_percent: 92.5, window_minutes: 7, min_samples: 30 }
    expect(readPoolErrorGuard({ pool_error_guard: saved })).toEqual(saved)
    const credentials: Record<string, unknown> = { pool_error_guard: saved, api_key: 'fixture' }
    applyPoolErrorGuard(credentials, false, saved)
    expect(credentials.pool_error_guard).toEqual({ ...saved, enabled: false })
    expect(credentials.api_key).toBe('fixture')
  })
  it('requires a bounded window, real sample floor and percentage', () => {
    const c = { ...readPoolErrorGuard(), enabled: true }
    expect(validPoolErrorGuard(c)).toBe(true)
    for (const invalid of [{ min_samples: 1 }, { min_samples: 2.5 }, { window_minutes: 61 }, { threshold_percent: 0 }, { threshold_percent: 90.001 }]) {
      expect(validPoolErrorGuard({ ...c, ...invalid })).toBe(false)
    }
  })
  it('uses the existing toggle and emits independent account settings', async () => {
    const w = mount(Fields, { props: { modelValue: readPoolErrorGuard() }, global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })], stubs: { NewFeatureBadge: true }
    } })
    await w.get('[data-testid="pool-guard-enabled"]').trigger('click')
    expect(w.emitted('update:modelValue')?.[0]?.[0]).toEqual({ ...readPoolErrorGuard(), enabled: true })
    await w.setProps({ modelValue: { ...readPoolErrorGuard(), enabled: true } })
    await w.get('[data-testid="pool-guard-threshold_percent"]').setValue('95')
    expect(w.emitted('update:modelValue')?.at(-1)?.[0]).toEqual({ ...readPoolErrorGuard(), enabled: true, threshold_percent: 95 })
    w.unmount()
  })
})

it('keeps new pool notices independent and shares dismissal across entry points and reloads', async () => {
  localStorage.clear()
  const pinia = createPinia()
  const store = useNewFeatureNoticeStore(pinia)
  store.dismiss(71, NEW_FEATURE_NOTICES.accountUpstreamHTTPErrorThreshold)
  const make = (p = pinia) => mount(Fields, { props: { modelValue: readPoolErrorGuard(), userId: 71 }, global: {
    plugins: [p, createI18n({ legacy: false, locale: 'en', messages: { en } })]
  } })
  const a = make(), b = make()
  expect(a.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
  await a.get('[data-testid="new-feature-badge"]').trigger('click')
  expect(b.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
  a.unmount(); b.unmount()
  const c = make(createPinia())
  expect(c.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
  const future = mount(NewFeatureBadge, { props: { noticeId: 'pool-followup-fixture', userId: 71 }, global: {
    plugins: [createPinia(), createI18n({ legacy: false, locale: 'en', messages: { en } })]
  } })
  expect(future.find('button').exists()).toBe(true)
  c.unmount(); future.unmount()
})
