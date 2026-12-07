import { createPinia } from 'pinia'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import type { OpsErrorInsightDetail } from '@/api/admin/ops'
import ErrorRequestInsights from '../ErrorRequestInsights.vue'
import zh from '@/i18n/locales/zh/errorInsights'
const global = { plugins: [createPinia(), createI18n({ legacy: false, locale: 'zh', messages: { zh: { errorInsights: zh, common: { loading: '加载中', noData: '无数据' } } } })], stubs: { Doughnut: true } }
describe('ErrorRequestInsights', () => {
  it('renders shared report counts and exact links while refusing executable HTML', () => {
    const link = '/admin/usage?tab=errors&report_key=' + 'a'.repeat(32) + '&model=model%2Fa+%2B+%E6%BC%A2'
    const wrapper = mount(ErrorRequestInsights, { props: { data: {
      total: 70, balance_mode: 'hide', types: [], accounts: [], groups: [], models: [], site_name: 'Isolated East',
      details_html: `<table><tbody><tr><td>North pool</td><td>70 / 100.0%</td><td><a href="${link.replaceAll('&', '&amp;')}">Matching errors</a></td></tr></tbody></table><script>bad()</script><img src=x onerror=bad()>`,
    }, loading: false, failed: false }, global })
    const details = wrapper.get('[data-testid="error-report-details"]')
    expect(details.text()).toContain('North pool')
    expect(details.text()).toContain('70 / 100.0%')
    expect(details.get('a').attributes('href')).toBe(link)
    expect(details.find('script').exists()).toBe(false)
    expect(details.find('img').exists()).toBe(false)
  })
  it('uses the full filtered count for all four dimensions and shows unknown buckets', async () => {
    const buckets = [{ key: '', label: '', count: 25 }, { key: '__other__', label: '__other__', count: 75 }]
    const wrapper = mount(ErrorRequestInsights, { props: { data: { total: 100, balance_mode: 'collapse', types: buckets, accounts: buckets, groups: buckets, models: buckets }, loading: false, failed: false }, global })
    await wrapper.get('button[aria-expanded]').trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(4)
    expect(wrapper.text()).toContain('25.0%')
    expect(wrapper.text()).toContain('75.0%')
    expect(wrapper.text()).toContain('未分配')
    expect(wrapper.text()).toContain('共 100 条')
  })
  it('summarizes the top three without changing full-window counts, and reveals exact safe links', async () => {
    const link = '/admin/usage?tab=errors&report_key=' + 'a'.repeat(32) + '&model=model%2Fa+%2B+%E6%BC%A2'
    const row: OpsErrorInsightDetail = { key: '1', reason_key: 'reason', platform: 'openai', account_id: 42, account_name: '<img src=x onerror=bad()>', group_id: 7, group_name: 'North', model: 'model/a + 漢', client_status: 200, upstream_status: null, code: 'upstream_error', code_source: 'record_type', reason: '<script>bad()</script> stream interrupted', class: 'stream_error', count: 25, first_seen: '2026-12-04T09:32:00.123Z', last_seen: '2026-12-04T09:33:00.123Z', url: link }
    const wrapper = mount(ErrorRequestInsights, { props: { data: {
      total: 100, balance_mode: 'hide', types: [], accounts: [], groups: [], models: [],
      details: [row, { ...row, key: '2', count: 15, url: 'javascript:alert(1)' }, { ...row, key: '3', count: 10, class: 'unknown', account_id: null }, { ...row, key: '4', count: 5 }],
      details_html: '<p>legacy markup must not replace structured details</p>',
    }, loading: false, failed: false }, global })
    expect(wrapper.findAll('[data-testid="error-report-row"]')).toHaveLength(3)
    expect(wrapper.text()).toContain('25.0%')
    expect(wrapper.text()).not.toContain('legacy markup')
    expect(wrapper.find('script, img').exists()).toBe(false)
    expect(wrapper.get('[data-testid="error-record-link"]').attributes('href')).toBe(link)
    expect(wrapper.find('a[href^="javascript:"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('HTTP 200 不证明成功')
    expect(wrapper.text()).toContain('未记录业务错误码')
    await wrapper.get('[data-testid="error-show-all"]').trigger('click')
    expect(wrapper.findAll('[data-testid="error-report-row"]')).toHaveLength(4)
    await wrapper.get('[data-testid="error-section-unknown"]').trigger('click')
    expect(wrapper.findAll('[data-testid="error-report-row"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('10.0%')
    await wrapper.setProps({ loading: true })
    expect(wrapper.find('[data-testid="error-report-details"]').exists()).toBe(false)
  })
  it('distinguishes loading, empty and failed states', async () => {
    const wrapper = mount(ErrorRequestInsights, { props: { data: null, loading: true, failed: false }, global })
    expect(wrapper.text()).toContain('加载中')
    await wrapper.setProps({ loading: false })
    expect(wrapper.text()).toContain('无数据')
    await wrapper.setProps({ failed: true })
    expect(wrapper.find('[role="alert"]').text()).toContain('加载失败')
    expect(wrapper.findAll('article')).toHaveLength(0)
  })
})
