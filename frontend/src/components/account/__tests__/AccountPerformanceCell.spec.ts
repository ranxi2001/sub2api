import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import { createPinia } from 'pinia'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import zh from '@/i18n/locales/zh'
import Cell from '../AccountPerformanceCell.vue'
import en from '@/i18n/locales/en'
const render = (metrics = {}) => mount(Cell, {props:{metrics},global:{plugins:[createI18n({legacy:false,locale:'en',messages:{en}})]}})
describe('Account performance rolling window',()=>{
 it('stacks all five metrics and allows wrapping below sm', () => {
  const w = render({avg_ttft_ms: 2870, p25_ttft_ms: 2700})
  expect(w.classes()).toContain('sm:min-w-[300px]')
  expect(w.classes()).toContain('max-sm:whitespace-normal')
  for (const row of w.findAll('[data-metric]')) {
   expect(row.classes()).toContain('max-sm:flex-col')
   expect(row.get('span:last-child.font-mono').classes()).toContain('sm:whitespace-nowrap')
  }
 })
 it('renders exactly five metric lines and missing samples as uncollected',()=>{
  const w=render();expect(w.findAll('[data-metric]')).toHaveLength(5)
  expect(w.get('[data-metric=ttft]').text()).toContain('Not collected')
  expect(w.text()).toContain('Degradation (30/60/180min)')
  expect(w.attributes('title')).toContain('Rolling 60 minutes')
 })
 it('uses the response window for labels and tooltip and updates after refresh',async()=>{
  const window_end='2026-11-02T01:00:00Z'
  const w=render({window_start:'2026-11-02T00:45:00Z',window_end})
  expect(w.text()).toContain('Degradation (30/60/180min)')
  expect(w.attributes('title')).toContain('Rolling 15 minutes')
  await w.setProps({metrics:{window_start:'2026-11-01T23:00:00Z',window_end}})
  expect(w.text()).toContain('Degradation (30/60/180min)')
  expect(w.attributes('title')).toContain('Rolling 120 minutes')
 })
 it('preserves a measured zero degradation and shows independent automatic pause',()=>{
  const w=render({avg_tps:25,degradation_percent_30m:0,quality_samples_30m:1,avg_ttft_ms:1500,paused:true})
  expect(w.text()).toContain('25.0 t/s');expect(w.text()).toContain('0% / — / —');expect(w.text()).toContain('1.50s')
  expect(w.text()).toContain('Automatically paused')
  expect(w.find('button').exists()).toBe(true)
 })
})

it('emits configure and distinguishes load failure from missing samples', async () => {
 const w=mount(Cell,{props:{unavailable:true},global:{plugins:[createI18n({legacy:false,locale:'en',messages:{en}})]}})
 expect(w.text()).toContain('Unavailable')
 await w.get('[data-testid="performance-configure"]').trigger('click')
 expect(w.emitted('configure')).toHaveLength(1)
})

describe('upstream HTTP response evidence', () => {
 it('keeps zero denominator and absent evidence unknown even if percent says zero', () => {
  const w=render({upstream_error:{percent:0,total:0,failures:0,source:'process_local_http_responses',observed_since:'2026-11-04T00:00:00Z',window_complete:true}})
  expect(w.get('[data-metric="upstream"]').text()).toContain('Not collected')
 })
 it('shows a measured zero only with samples and refreshes the counts and selected window', async () => {
  const w=render({upstream_error:{percent:0,total:2,failures:0,source:'process_local_http_responses',observed_since:'2026-11-04T00:00:00Z',window_complete:true}})
  expect(w.get('[data-metric="upstream"]').text()).toContain('0.0%')
  await w.setProps({metrics:{window_start:'2026-11-04T00:00:00Z',window_end:'2026-11-04T00:15:00Z',upstream_error:{percent:50,total:2,failures:1,source:'process_local_http_responses',observed_since:'2026-11-04T00:10:00Z',window_complete:false}}})
  expect(w.get('[data-metric="upstream"]').text()).toContain('50.0%')
  expect(w.get('[data-metric="upstream"]').text()).toContain('local')
  await w.get('[data-testid="upstream-error-help"]').trigger('click')
  expect(document.body.textContent).toContain('1 / 2')
  expect(document.body.textContent).toContain('15 minutes')
  expect(document.body.textContent).toContain('Partial history')
  expect(document.body.textContent).toContain('HTTP 200')
  expect(document.body.textContent).toContain('not the final user error rate')
  w.unmount()
 })
})


describe('performance distributions', () => {
 it.each([
  ['ttft', {avg_ttft_ms:13220, p25_ttft_ms:3430}, '13.22s / 3.43s', 'amber', 'emerald'],
  ['cache', {avg_cache_percent:52, cache_p95_percent:98.9}, '52.0% / 98.9%', 'amber', 'emerald'],
  ['ttft', {avg_ttft_ms:4000, p25_ttft_ms:2000}, '4.00s / 2.00s', 'emerald', 'emerald'],
  ['cache', {avg_cache_percent:90, cache_p95_percent:99}, '90.0% / 99.0%', 'emerald', 'emerald'],
  ['ttft', {avg_ttft_ms:4000, p25_ttft_ms:null}, '4.00s / —', 'emerald', 'gray'],
  ['cache', {avg_cache_percent:90, cache_p95_percent:null}, '90.0% / —', 'emerald', 'gray'],
 ] as const)('colors %s values independently for %j', (key, metrics, text, avg, percentile) => {
  const w = render({ ...metrics, cache_samples: 3 })
  const pair = w.get(`[data-metric="${key}"] > span:last-child`)
  expect(pair.text()).toBe(text)
  const parts = pair.findAll('span')
  expect(parts.map(part => part.text())).toEqual(text.split(' '))
  for (const [i, color] of [avg, 'gray', percentile].entries()) {
   expect(parts[i].classes()).toEqual(expect.arrayContaining([
    `text-${color}-${color === 'gray' ? 500 : 600}`, `dark:text-${color}-400`,
   ]))
  }
  w.unmount()
 })
 it.each([
  [{avg_cache_percent:54.5, cache_p95_percent:98.8}, '54.5% / 98.8%'],
  [{avg_cache_percent:54.5}, '54.5% / —'],
  [{cache_p95_percent:0}, '— / 0.0%'],
  [{avg_cache_percent:null, cache_p95_percent:null}, 'Preparing statistics'],
 ] as const)('renders cache values %j', (metrics, expected) => {
  const w = render({ ...metrics, cache_samples: 3 })
  expect(w.get('[data-metric="cache"]').text()).toContain(expected)
  w.unmount()
 })
 it('keeps TTFT and fixed probe windows independent of decision metrics', async () => {
  const w = render({avg_ttft_ms:6180,p25_ttft_ms:2300,degradation_percent:99,
   degradation_percent_30m:0,quality_samples_30m:2,degradation_percent_60m:5,quality_samples_60m:20,
   degradation_percent_180m:12,quality_samples_180m:100})
  expect(w.text()).toContain('6.18s / 2.30s')
  expect(w.text()).toContain('0% / 5% / 12%')
  await w.setProps({metrics:{avg_ttft_ms:0,degradation_percent_30m:0,quality_samples_30m:0,degradation_percent_60m:5,quality_samples_60m:20}})
  expect(w.text()).toContain('0.00s / —')
  expect(w.text()).toContain('— / 5% / —')
  w.unmount()
 })
 it.each([0, 70, 100])('shows a measured %s percent', value => {
  const w = render({ avg_cache_percent: value, cache_samples: 2 })
  expect(w.get('[data-metric="cache"]').text()).toContain(value.toFixed(1) + '%')
  w.unmount()
 })
 it.each([
  {}, { avg_cache_percent: null, cache_samples: 0 },
  { avg_cache_percent: 0, cache_samples: 0 }, { avg_cache_percent: 50 },
  { avg_cache_percent: -1, cache_samples: 1 }, { avg_cache_percent: 101, cache_samples: 1 },
  { avg_cache_percent: NaN, cache_samples: 1 }, { avg_cache_percent: Infinity, cache_samples: 1 },
 ])('keeps missing or invalid evidence unknown: %j', metrics => {
  const w = render(metrics)
  expect(w.get('[data-metric="cache"]').text()).toContain('Preparing statistics')
  w.unmount()
 })
 it.each(['en', 'zh'])('explains request weighting, samples and refreshed window in %s', async locale => {
  const w = mount(Cell, { props: { metrics: { avg_cache_percent: 70, cache_samples: 2 } }, global: { plugins: [createI18n({legacy:false,locale,messages:{en,zh}})] } })
  await w.get('[data-testid="cache-help"]').trigger('click')
  expect(document.body.textContent).toContain(locale === 'zh' ? '算术平均' : 'Arithmetic mean')
  expect(document.body.textContent).toContain(locale === 'zh' ? '有效样本 2 条' : 'Valid samples: 2')
  await w.setProps({ metrics: { avg_cache_percent: 0, cache_samples: 1, window_start: '2026-11-12T00:00:00Z', window_end: '2026-11-12T00:15:00Z' } })
  expect(document.body.textContent).toContain(locale === 'zh' ? '最近15分钟' : 'last 15 minutes')
  expect(w.get('[data-metric="cache"]').text()).toContain('0.0%')
  await w.setProps({ unavailable: true })
  expect(w.get('[data-metric="cache"]').text()).toContain(locale === 'zh' ? '暂不可用' : 'Unavailable')
  w.unmount()
 })
 it('keeps A dismissed, shares B dismissal across entries and reloads, and permits a future C', async () => {
  localStorage.clear()
  const A = NEW_FEATURE_NOTICES.accountUpstreamHTTPErrorRate
  const B = NEW_FEATURE_NOTICES.accountPerformanceDistribution
  const pinia = createPinia()
  useNewFeatureNoticeStore(pinia).dismiss(41, A)
  const open = (store = pinia) => mount(Cell, { props: { noticeUserId: 41 }, global: { plugins: [store, createI18n({legacy:false,locale:'en',messages:{en}})] } })
  const first = open(), second = open()
  const badge = '[data-metric="cache"] [data-testid="new-feature-badge"]'
  expect(first.find('[data-metric="upstream"] [data-testid="new-feature-badge"]').exists()).toBe(false)
  expect(first.find(badge).exists()).toBe(true)
  await first.get(badge).trigger('click')
  expect(second.find(badge).exists()).toBe(false)
  first.unmount(); second.unmount()
  const reloaded = createPinia()
  const third = open(reloaded)
  expect(third.find(badge).exists()).toBe(false)
  const future = mount(NewFeatureBadge, { props: { noticeId: 'future-cache-feature-c', userId: 41 }, global: { plugins: [reloaded, createI18n({legacy:false,locale:'en',messages:{en}})] } })
  expect(future.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
  expect(useNewFeatureNoticeStore(reloaded).isDismissed(41, A)).toBe(true)
  expect(useNewFeatureNoticeStore(reloaded).isDismissed(41, B)).toBe(true)
  third.unmount(); future.unmount(); localStorage.clear()
 })
})

describe('cached performance snapshots', () => {
 it('keeps local upstream evidence visible while database statistics warm up', async () => {
  const metrics = { statistics_status: 'pending', upstream_error: { source: 'process_local_http_responses', total: 10, failures: 1, percent: 10 } }
  const w = render(metrics)
  expect(w.get('[data-metric="tps"]').text()).toContain('Preparing statistics')
  expect(w.get('[data-metric="upstream"]').text()).toContain('10.0%')
  await w.setProps({ metrics: { ...metrics, statistics_status: 'unavailable' } })
  expect(w.get('[data-metric="tps"]').text()).toContain('Unavailable')
  expect(w.get('[data-metric="upstream"]').text()).toContain('10.0%')
  w.unmount()
 })
 it('labels stale snapshots without inventing new samples or timestamps', () => {
  const w = render({ statistics_status: 'stale', statistics_updated_at: '2026-11-19T07:00:00Z', avg_tps: 20, quality_samples: 0, degradation_percent: null })
  expect(w.get('[data-metric="tps"]').text()).toContain('20.0 t/s')
  expect(w.get('[data-metric="degradation"]').text()).toContain('— / — / —')
  expect(w.get('[data-testid="performance-snapshot"]').text()).toContain('Refreshing')
  expect(w.get('[data-testid="performance-snapshot"]').attributes('title')).toBe('2026-11-19T07:00:00Z')
  w.unmount()
 })
})
