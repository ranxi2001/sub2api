import { createPinia } from 'pinia'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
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
  it('uses the full filtered count for all four dimensions and shows unknown buckets', () => {
    const buckets = [{ key: '', label: '', count: 25 }, { key: '__other__', label: '__other__', count: 75 }]
    const wrapper = mount(ErrorRequestInsights, { props: { data: { total: 100, balance_mode: 'collapse', types: buckets, accounts: buckets, groups: buckets, models: buckets }, loading: false, failed: false }, global })
    expect(wrapper.findAll('article')).toHaveLength(4)
    expect(wrapper.text()).toContain('25.0%')
    expect(wrapper.text()).toContain('75.0%')
    expect(wrapper.text()).toContain('未分配')
    expect(wrapper.text()).toContain('共 100 条')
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
