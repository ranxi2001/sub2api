import { describe, expect, it } from 'vitest'
import { client as apiClient, settle as flushPromises, render, wrapper } from './prioritySchedulingFixture'
import zh from '@/i18n/locales/zh/priorityScheduling'
import en from '@/i18n/locales/en/priorityScheduling'

describe('priority performance controls replace legacy quantile controls', () => {
  it('keeps all stored fields editable inside collapsed advanced settings', async () => {
    render(); await flushPromises()
    const advanced = wrapper!.get('[data-testid="advanced-settings"]')
    expect(advanced.attributes('open')).toBeUndefined()
    await advanced.get('[data-testid="latency-percentile"]').setValue(95)
    await advanced.get('[data-testid="latency-measurement"]').setValue('attributed_v1')
    await advanced.get('[data-testid="error_rate_prior_samples"]').setValue(8)
    await advanced.get('[data-testid="quality_max_age_hours"]').setValue(12)
    await wrapper!.get('[data-testid="target_tps"]').setValue(60)
    await wrapper!.get('[data-testid="target_ttft_ms"]').setValue(5000)
    await wrapper!.get('form').trigger('submit'); await flushPromises()
    expect(apiClient.put).toHaveBeenCalledWith('/admin/priority-scheduling/config',expect.objectContaining({target_tps:60,target_ttft_ms:5000, latency_percentile:95, latency_measurement:'attributed_v1',error_rate_prior_samples:8,quality_max_age_hours:12}))
  })
  it('labels the same shared metrics and sources in both languages', () => {
    expect(zh.load_weight).toBe('平均 TPS'); expect(en.load_weight).toBe('Average TPS')
    expect(zh.analysis.notice).toContain('账号管理'); expect(en.analysis.notice).toContain('account management')
    expect(zh.errorRateHint).toContain('HTTP'); expect(en.errorRateHint).toContain('HTTP')
  })
})
