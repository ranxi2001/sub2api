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
