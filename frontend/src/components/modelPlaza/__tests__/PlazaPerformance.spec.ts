import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import type { PlazaPerformance } from '@/api/modelPlaza'
import zh from '@/i18n/locales/zh/dashboard'
import PlazaPerformancePanel from '../PlazaPerformancePanel.vue'

const get = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: { get } }))
enableAutoUnmount(afterEach)
afterEach(() => { get.mockReset() })

const empty = { success_rate: null, avg_ttft_ms: null, avg_latency_ms: null }
const sample = { success_rate: 98.75, avg_ttft_ms: 450, avg_latency_ms: 1360 }
const failed = { ...empty, success_rate: 0 }
function result(summary: PlazaPerformance['summary'] = sample) {
  const data: PlazaPerformance = {
    start: '2026-12-01T03:00:00Z', bucket_seconds: 3600, summary,
    buckets: Array.from({ length: 24 }, (_, i) => [3, 22].includes(i) ? empty : i === 5 ? failed : summary)
  }
  return { data }
}

function render() {
  return mount(PlazaPerformancePanel, {
    attachTo: document.body,
    props: { groupId: 3, model: { name: 'Model+X/V1', platform: 'openai' } },
    global: { plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })], stubs: { Icon: true } }
  })
}

describe('Model Plaza performance', () => {
  it('distinguishes missing and failed hours, breaks lines and allows keyboard navigation', async () => {
    get.mockResolvedValue(result())
    const w = render()
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/model-plaza/performance', expect.objectContaining({
      params: { group_id: 3, model: undefined, platform: undefined }
    }))
    expect(w.findAll('[data-hour]')).toHaveLength(24)
    expect(w.find('[data-metric="output_tokens_per_second"]').exists()).toBe(false)
    expect(w.get('[data-hour="3"]').attributes('aria-label')).toContain('成功率 无样本')
    expect(w.get('[data-hour="5"]').attributes('aria-label')).toContain('成功率 0%')
    expect(w.get('path').attributes('d').match(/M/g)).toHaveLength(4)
    expect(w.text()).toContain('450 ms')
    expect(w.text()).toContain('1.36 s')
    await w.get('[data-metric="success_rate"]').trigger('click')
    expect(w.get('path').attributes('d').match(/M/g)).toHaveLength(3)
    await w.get('[data-hour="23"]').trigger('keydown', { key: 'ArrowLeft' })
    expect(document.activeElement).toBe(w.get('[data-hour="22"]').element)
    expect(w.text()).toContain('无样本')
    await w.get('[data-hour="5"]').trigger('click')
    expect(w.text()).toContain('0%')
    const plot = w.get('[data-hour="5"]').element.parentElement!
    vi.spyOn(plot, 'getBoundingClientRect').mockReturnValue(new DOMRect(20, 0, 240, 120))
    await w.get('[data-hour="5"]').trigger('touchmove', { touches: [{ clientX: 144 }] })
    expect(w.get('[data-hour="12"]').attributes('tabindex')).toBe('0')
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('shows the API throughput series only for measured data and leaves bucket gaps', async () => {
    get.mockResolvedValue(result({ ...sample, output_tokens_per_second: 46.38 }))
    const w = render()
    await flushPromises()
    await w.get('[data-metric="output_tokens_per_second"]').trigger('click')
    expect(w.text()).toContain('46.4 tok/s')
    expect(w.get('[data-hour="3"]').attributes('aria-label')).toContain('输出吞吐 无样本')
    expect(w.get('path').attributes('d').match(/M/g)).toHaveLength(4)
  })

  it('cancels stale queries and sends exact platform and model only in model scope', async () => {
    let resolveFirst!: (value: ReturnType<typeof result>) => void
    get.mockReturnValueOnce(new Promise(resolve => { resolveFirst = resolve }))
      .mockResolvedValueOnce(result(empty)).mockResolvedValueOnce(result())
    const w = render()
    await w.get('[data-scope="model"]').trigger('click')
    await flushPromises()
    expect(get.mock.calls[0][1].signal.aborted).toBe(true)
    expect(get.mock.calls[1][1].params).toEqual({ group_id: 3, model: 'Model+X/V1', platform: 'openai' })
    resolveFirst(result())
    await flushPromises()
    expect(w.text()).toContain('暂无监控样本')
    expect(w.find('svg').exists()).toBe(false)
    await w.setProps({ groupId: 4 })
    await flushPromises()
    expect(get.mock.calls[2][1].params.group_id).toBe(4)
    expect(w.text()).toContain('98.75%')
    w.unmount()
    expect(get.mock.calls[2][1].signal.aborted).toBe(true)
  })

  it('retries a failed request and falls back to success when latency is unavailable', async () => {
    get.mockRejectedValueOnce(new Error('Unavailable')).mockResolvedValueOnce(result(failed))
    const w = render()
    await flushPromises()
    await w.get('[role="status"] button').trigger('click')
    await flushPromises()
    expect(w.get('[data-metric="success_rate"]').attributes('aria-pressed')).toBe('true')
    expect(w.get('[data-metric="avg_ttft_ms"]').attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('0%')
  })
})
